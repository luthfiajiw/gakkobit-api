package speaking

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"nihon-no-hikari-api/internal/learningaccess"
	"slices"
	"sort"
	"strings"
	"time"

	"nihon-no-hikari-api/internal/activity"
	"nihon-no-hikari-api/internal/speech"
	"nihon-no-hikari-api/pkg/db"
	"nihon-no-hikari-api/pkg/utils"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

type Service interface {
	GetQuota(ctx context.Context, userID uuid.UUID) (QuotaInfo, error)
	IssueAssessmentToken(ctx context.Context, userID uuid.UUID) (AssessmentTokenData, error)
	RecordResult(ctx context.Context, userID uuid.UUID, req RecordResultRequest) (RecordResultData, error)
	ListShadowingDeck(ctx context.Context, userID uuid.UUID, f ShadowingFilter) ([]ShadowingItem, utils.PaginationMeta, error)
}

type service struct {
	tx             db.WithTx
	repo           Repository
	activity       activity.Recorder
	tokens         TokenExchanger
	levelAccess    LevelAccessChecker
	storage        MediaURLBuilder
	dailyLimit     int
	maxDurationSec int
	clock          func() time.Time
}

func NewService(
	tx db.WithTx,
	repo Repository,
	act activity.Recorder,
	tokens TokenExchanger,
	levelAccess LevelAccessChecker,
	storage MediaURLBuilder,
	dailyLimit int,
	maxDurationSec int,
) Service {
	if levelAccess == nil {
		levelAccess = AllowAllLevelAccess{}
	}
	if dailyLimit <= 0 {
		dailyLimit = DefaultDailyQuota
	}
	if maxDurationSec <= 0 {
		maxDurationSec = DefaultMaxDurationSec
	}
	return &service{
		tx:             tx,
		repo:           repo,
		activity:       act,
		tokens:         tokens,
		levelAccess:    levelAccess,
		storage:        storage,
		dailyLimit:     dailyLimit,
		maxDurationSec: maxDurationSec,
		clock:          time.Now,
	}
}

func (s *service) now() time.Time {
	if s.clock != nil {
		return s.clock()
	}
	return time.Now()
}

func (s *service) execTx(ctx context.Context, fn func(repo Repository) error) error {
	if s.tx != nil {
		return s.tx.Exec(ctx, func(tx pgx.Tx) error {
			return fn(s.repo.UseTx(tx))
		})
	}
	return fn(s.repo)
}

func (s *service) buildQuota(used int, localDay time.Time) QuotaInfo {
	remaining := s.dailyLimit - used
	if remaining < 0 {
		remaining = 0
	}
	return QuotaInfo{
		DailyLimit:         s.dailyLimit,
		UsedToday:          used,
		Remaining:          remaining,
		MaxDurationSeconds: s.maxDurationSec,
		LocalDay:           localDay.Format("2006-01-02"),
	}
}

func (s *service) publicURL(bucket, path string) string {
	if bucket == "" || path == "" || s.storage == nil || !s.storage.Enabled() {
		return ""
	}
	return s.storage.PublicURL(bucket, path)
}

func (s *service) GetQuota(ctx context.Context, userID uuid.UUID) (QuotaInfo, error) {
	tz, err := s.repo.GetUserTimezone(ctx, userID)
	if err != nil {
		return QuotaInfo{}, err
	}
	localDay, _, _ := activity.LocalDay(s.now(), tz)
	used, err := s.repo.GetDailyUsage(ctx, userID, localDay)
	if err != nil {
		return QuotaInfo{}, err
	}
	return s.buildQuota(used, localDay), nil
}

func (s *service) IssueAssessmentToken(ctx context.Context, userID uuid.UUID) (AssessmentTokenData, error) {
	quota, err := s.GetQuota(ctx, userID)
	if err != nil {
		return AssessmentTokenData{}, err
	}
	if quota.UsedToday >= quota.DailyLimit {
		return AssessmentTokenData{}, ErrQuotaExceeded
	}
	if s.tokens == nil {
		return AssessmentTokenData{}, ErrSpeechNotConfigured
	}
	tok, err := s.tokens.ExchangeToken(ctx)
	if err != nil {
		switch {
		case errors.Is(err, speech.ErrNotConfigured):
			return AssessmentTokenData{}, ErrSpeechNotConfigured
		case errors.Is(err, speech.ErrUpstreamTimeout):
			return AssessmentTokenData{}, ErrSpeechTimeout
		default:
			return AssessmentTokenData{}, ErrSpeechUpstream
		}
	}
	return AssessmentTokenData{
		Token:     tok.Token,
		Region:    tok.Region,
		ExpiresAt: tok.ExpiresAt,
		Quota:     quota,
	}, nil
}

func (s *service) RecordResult(ctx context.Context, userID uuid.UUID, req RecordResultRequest) (RecordResultData, error) {
	if err := req.Validate(s.maxDurationSec); err != nil {
		return RecordResultData{}, err
	}

	now := s.now()
	overall := roundScore(req.OverallScore)
	accuracy := roundScore(req.AccuracyScore)
	fluency := roundScore(req.FluencyScore)
	completeness := roundScore(req.CompletenessScore)

	var (
		localDay  time.Time
		usedAfter int
		best      BestScoreRow
		isNewBest bool
		replayed  bool
	)
	err := s.execTx(ctx, func(repo Repository) error {
		tz, err := repo.GetUserTimezone(ctx, userID)
		if err != nil {
			return err
		}
		localDay, _, _ = activity.LocalDay(now, tz)

		var levelID *uuid.UUID
		if req.Level != "" {
			id, err := repo.ResolveLevelID(ctx, req.Level)
			if err != nil {
				return err
			}
			allowed, err := s.levelAccess.CanAccessLevel(ctx, userID, id)
			if err != nil {
				return err
			}
			if !allowed {
				return ErrLevelAccessRequired
			}
			levelID = &id
		}

		if recorder, ok := repo.(interface {
			recordSpeakingHistory(context.Context, activity.HistoryCompletion, RecordResultRequest) (bool, error)
			previousSpeakingScore(context.Context, uuid.UUID, uuid.UUID, RecordResultRequest) (float64, error)
		}); ok {
			resultID := uuid.New()
			if req.ResultID != nil {
				resultID = *req.ResultID
			}
			inserted, err := recorder.recordSpeakingHistory(ctx, activity.HistoryCompletion{
				UserID: userID, RecordID: resultID, Origin: "speaking_result", Kind: "speaking_assessed",
				Title: req.ReferenceText, Level: req.Level, OccurredAt: now,
				Metadata: map[string]any{
					"source_type": req.SourceType, "item_key": req.ItemKey, "duration_ms": req.DurationMs,
					"overall_score": overall, "accuracy": accuracy, "fluency": fluency, "completeness": completeness,
				},
			}, req)
			if err != nil {
				return err
			}
			if !inserted {
				replayed = true
				overall, err = recorder.previousSpeakingScore(ctx, userID, resultID, req)
				if err != nil {
					return err
				}
				scores, err := repo.ListBestScoresMap(ctx, userID, string(req.SourceType))
				if err != nil {
					return err
				}
				best = scores[scoreMapKey(req.SourceType, req.ItemKey)]
				usedAfter, err = repo.GetDailyUsage(ctx, userID, localDay)
				return err
			}
		}
		usedAfter, err = repo.IncrementDailyUsageIfUnderLimit(ctx, userID, localDay, s.dailyLimit)
		if err != nil {
			return err
		}

		best, isNewBest, err = repo.UpsertBestScore(
			ctx, userID, req.SourceType, req.ItemKey, levelID,
			overall, accuracy, fluency, completeness,
		)
		return err
	})
	if err != nil {
		return RecordResultData{}, err
	}

	var xpRes activity.RecordResult
	if s.activity != nil && !replayed {
		keyBase := fmt.Sprintf("%s:%s:%s", activity.KindSpeakingPractice, req.SourceType, req.ItemKey)
		xpRes, err = s.activity.Record(ctx, activity.RecordInput{
			UserID:          userID,
			Kind:            activity.KindSpeakingPractice,
			XP:              XPSpeaking,
			IdempotencyKey:  keyBase,
			DedupByLocalDay: true,
			OccurredAt:      now,
		})
		if err != nil {
			return RecordResultData{}, err
		}
	}

	return RecordResultData{
		SourceType:            req.SourceType,
		ItemKey:               req.ItemKey,
		OverallScore:          overall,
		BestOverallScore:      roundScore(best.BestOverallScore),
		BestAccuracyScore:     roundScore(best.BestAccuracyScore),
		BestFluencyScore:      roundScore(best.BestFluencyScore),
		BestCompletenessScore: roundScore(best.BestCompletenessScore),
		IsNewBest:             isNewBest,
		AttemptsCount:         best.AttemptsCount,
		Quota:                 s.buildQuota(usedAfter, localDay),
		XPAwarded:             xpRes.XPAwarded,
		TodayXP:               xpRes.TodayXP,
		DailyXPGoal:           xpRes.DailyXPGoal,
		CurrentStreak:         xpRes.CurrentStreak,
	}, nil
}

type readingAnnotationJSON struct {
	Paragraphs []struct {
		Index     int `json:"index"`
		Sentences []struct {
			Text   string `json:"text"`
			Tokens []struct {
				Surface string `json:"surface"`
				Reading string `json:"reading"`
			} `json:"tokens"`
		} `json:"sentences"`
	} `json:"paragraphs"`
}

type listeningTurnJSON struct {
	Speaker  string     `json:"speaker"`
	Voice    string     `json:"voice"`
	Text     string     `json:"text"`
	Furigana []Furigana `json:"furigana"`
	PauseMs  int        `json:"pause_ms"`
}

func parseFuriganaJSON(raw []byte) []Furigana {
	if len(raw) == 0 {
		return nil
	}
	var out []Furigana
	if err := json.Unmarshal(raw, &out); err != nil || len(out) == 0 {
		return nil
	}
	return out
}

func (s *service) ListShadowingDeck(ctx context.Context, userID uuid.UUID, f ShadowingFilter) ([]ShadowingItem, utils.PaginationMeta, error) {
	if err := f.Validate(); err != nil {
		return nil, utils.PaginationMeta{}, err
	}

	levels, err := s.repo.ListLevels(ctx)
	if err != nil {
		return nil, utils.PaginationMeta{}, err
	}

	allowedLevelIDs := make([]uuid.UUID, 0, len(levels))
	for _, lvl := range levels {
		if f.Level != "" && lvl.Code != f.Level {
			continue
		}
		allowed, err := s.levelAccess.CanAccessLevel(ctx, userID, lvl.ID)
		if err != nil {
			return nil, utils.PaginationMeta{}, err
		}
		if !allowed {
			if f.Level != "" {
				return nil, utils.PaginationMeta{}, ErrLevelAccessRequired
			}
			continue
		}
		allowedLevelIDs = append(allowedLevelIDs, lvl.ID)
	}

	if len(allowedLevelIDs) == 0 {
		return make([]ShadowingItem, 0), utils.BuildPaginationMeta(f.Pagination, 0), nil
	}

	bestScores, err := s.repo.ListBestScoresMap(ctx, userID, f.Source)
	if err != nil {
		return nil, utils.PaginationMeta{}, err
	}

	include := func(src SourceType) bool {
		return f.Source == "all" || f.Source == string(src)
	}

	items := make([]ShadowingItem, 0)

	if include(SourceTypeKotoba) {
		rows, err := s.repo.ListKotobaShadowingSources(ctx, allowedLevelIDs)
		if err != nil {
			return nil, utils.PaginationMeta{}, err
		}
		for _, r := range rows {
			wordText := strings.TrimSpace(r.Kanji)
			if wordText != "" {
				items = append(items, ShadowingItem{
					SourceType:    SourceTypeKotoba,
					ItemKey:       "word:" + r.VocabID.String(),
					Level:         r.LevelCode,
					Japanese:      wordText,
					Furigana:      parseFuriganaJSON(r.FuriganaJSON),
					Reading:       strings.TrimSpace(r.Hiragana),
					TranslationID: strings.TrimSpace(r.Translation),
					ContextTitle:  strings.TrimSpace(r.TopicTitle),
				})
			}
			exampleJP := strings.TrimSpace(r.ExampleJapanese)
			if exampleJP != "" {
				ctxTitle := strings.TrimSpace(r.TopicTitle)
				if wordText != "" {
					ctxTitle = ctxTitle + " · " + wordText
				}
				items = append(items, ShadowingItem{
					SourceType:    SourceTypeKotoba,
					ItemKey:       "example:" + r.VocabID.String(),
					Level:         r.LevelCode,
					Japanese:      exampleJP,
					TranslationID: strings.TrimSpace(r.ExampleIndonesian),
					ContextTitle:  ctxTitle,
				})
			}
		}
	}

	if include(SourceTypeGrammar) {
		rows, err := s.repo.ListGrammarShadowingSources(ctx, allowedLevelIDs)
		if err != nil {
			return nil, utils.PaginationMeta{}, err
		}
		for _, r := range rows {
			jp := strings.TrimSpace(r.Japanese)
			if jp == "" {
				continue
			}
			ctxTitle := strings.TrimSpace(r.Pattern)
			if m := strings.TrimSpace(r.MeaningShort); m != "" {
				ctxTitle = ctxTitle + " — " + m
			}
			items = append(items, ShadowingItem{
				SourceType:    SourceTypeGrammar,
				ItemKey:       "example:" + r.ExampleID.String(),
				Level:         r.LevelCode,
				Japanese:      jp,
				Furigana:      parseFuriganaJSON(r.FuriganaJSON),
				TranslationID: strings.TrimSpace(r.Indonesian),
				ContextTitle:  ctxTitle,
			})
		}
	}

	if include(SourceTypeReading) {
		rows, err := s.repo.ListReadingShadowingSources(ctx, allowedLevelIDs)
		if err != nil {
			return nil, utils.PaginationMeta{}, err
		}
		for _, r := range rows {
			var ann readingAnnotationJSON
			if err := json.Unmarshal(r.AnnotationJSON, &ann); err != nil {
				continue
			}
			var translations []string
			_ = json.Unmarshal(r.TranslationsJSON, &translations)

			for pIdx, para := range ann.Paragraphs {
				paraTranslation := ""
				if pIdx < len(translations) {
					paraTranslation = strings.TrimSpace(translations[pIdx])
				}
				for sIdx, sent := range para.Sentences {
					text := strings.TrimSpace(sent.Text)
					if text == "" {
						continue
					}
					var furi []Furigana
					if len(sent.Tokens) > 0 {
						furi = make([]Furigana, 0, len(sent.Tokens))
						for _, tok := range sent.Tokens {
							reading := ""
							if tok.Reading != "" && tok.Reading != tok.Surface {
								reading = tok.Reading
							}
							furi = append(furi, Furigana{Text: tok.Surface, Reading: reading})
						}
					}
					items = append(items, ShadowingItem{
						SourceType:    SourceTypeReading,
						ItemKey:       fmt.Sprintf("sentence:%s:%d:%d", r.ReadingID.String(), pIdx, sIdx),
						Level:         r.LevelCode,
						Japanese:      text,
						Furigana:      furi,
						TranslationID: paraTranslation,
						ContextTitle:  strings.TrimSpace(r.Title),
					})
				}
			}
		}
	}

	if include(SourceTypeListening) {
		rows, err := s.repo.ListListeningShadowingSources(ctx, allowedLevelIDs)
		if err != nil {
			return nil, utils.PaginationMeta{}, err
		}
		for _, r := range rows {
			var turns []listeningTurnJSON
			if err := json.Unmarshal(r.ScriptJSON, &turns); err != nil {
				continue
			}
			audioURL := s.publicURL(r.AudioBucket, r.AudioObjectPath)
			for tIdx, turn := range turns {
				text := strings.TrimSpace(turn.Text)
				if text == "" {
					continue
				}
				ctxTitle := strings.TrimSpace(r.SetTitle)
				if spk := strings.TrimSpace(turn.Speaker); spk != "" {
					ctxTitle = ctxTitle + " · " + spk
				}
				var furi []Furigana
				if len(turn.Furigana) > 0 {
					furi = turn.Furigana
				}
				items = append(items, ShadowingItem{
					SourceType:    SourceTypeListening,
					ItemKey:       fmt.Sprintf("turn:%s:%d", r.ItemID.String(), tIdx),
					Level:         r.LevelCode,
					Japanese:      text,
					Furigana:      furi,
					TranslationID: "",
					ContextTitle:  ctxTitle,
					AudioURL:      audioURL,
				})
			}
		}
	}

	if p := learningaccess.From(ctx); p != nil {
		items = slices.DeleteFunc(items, func(i ShadowingItem) bool { return !p.Phrase(string(i.SourceType), i.ItemKey) })
	}
	// Attach user best scores and sort deterministically by level -> source (preserving DB order within each bucket).
	for i := range items {
		if score, ok := bestScores[scoreMapKey(items[i].SourceType, items[i].ItemKey)]; ok {
			v := roundScore(score.BestOverallScore)
			items[i].BestOverallScore = &v
			items[i].AttemptsCount = score.AttemptsCount
		}
	}

	sort.SliceStable(items, func(i, j int) bool {
		li, lj := levelRank(items[i].Level), levelRank(items[j].Level)
		if li != lj {
			return li < lj
		}
		return sourceRank(items[i].SourceType) < sourceRank(items[j].SourceType)
	})

	total := len(items)
	meta := utils.BuildPaginationMeta(f.Pagination, total)

	if f.Pagination.Paginated {
		offset := f.Pagination.Offset()
		if offset >= total {
			return make([]ShadowingItem, 0), meta, nil
		}
		end := offset + f.Pagination.Limit
		if end > total {
			end = total
		}
		return items[offset:end], meta, nil
	}
	return items, meta, nil
}
