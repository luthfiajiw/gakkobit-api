package jlpt

import (
	"context"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"nihon-no-hikari-api/internal/activity"
	"nihon-no-hikari-api/internal/listening"
	"nihon-no-hikari-api/pkg/db"
	"nihon-no-hikari-api/pkg/utils"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

type MistakesService interface {
	// Capture hooks (called by Mock JLPT, Placement, Lesson MC, Choukai, Dokkai, Bunpou ★)
	RecordJLPTQuestionAnswer(ctx context.Context, userID uuid.UUID, q StoredQuestion, sourceCtx MistakeSourceContext, isCorrect bool) error
	RecordLessonMistake(ctx context.Context, userID, questionID uuid.UUID) error
	RecordListeningAnswer(ctx context.Context, userID, itemID uuid.UUID, levelCode string, itemType listening.ItemType, isCorrect bool) error
	RecordReadingAnswer(ctx context.Context, userID, questionID uuid.UUID, levelCode string, isCorrect bool) error
	RecordGrammarStarAnswer(ctx context.Context, userID, grammarPointID, exampleID uuid.UUID, levelCode string, isCorrect bool) error

	// Student Mistake Bank & Review Quiz
	ListMistakes(ctx context.Context, userID uuid.UUID, f MistakeFilter) (MistakeListData, utils.PaginationMeta, error)
	ArchiveMistake(ctx context.Context, userID, mistakeID uuid.UUID) (MistakeListItem, error)
	UnarchiveMistake(ctx context.Context, userID, mistakeID uuid.UUID) (MistakeListItem, error)
	GetReviewSession(ctx context.Context, userID uuid.UUID, f MistakeFilter, limit int) (MistakeReviewSessionData, error)
	SubmitReviewAnswer(ctx context.Context, userID, mistakeID uuid.UUID, req SubmitMistakeReviewRequest) (SubmitMistakeReviewData, error)

	// Weakness Analysis & SRS Recommendations
	GetWeaknessAnalysis(ctx context.Context, userID uuid.UUID, level string) (WeaknessAnalysisData, error)
}

type mistakesService struct {
	tx       db.WithTx
	repo     MistakesRepository
	activity activity.Recorder
	storage  listening.MediaStorage
	clock    func() time.Time
}

func NewMistakesService(
	tx db.WithTx,
	repo MistakesRepository,
	activityRecorder activity.Recorder,
	storage listening.MediaStorage,
) MistakesService {
	return &mistakesService{
		tx:       tx,
		repo:     repo,
		activity: activityRecorder,
		storage:  storage,
		clock:    time.Now,
	}
}

func (s *mistakesService) now() time.Time {
	if s.clock != nil {
		return s.clock().UTC()
	}
	return time.Now().UTC()
}

func (s *mistakesService) execTx(ctx context.Context, fn func(repo MistakesRepository) error) error {
	if s.tx != nil {
		return s.tx.Exec(ctx, func(tx pgx.Tx) error {
			return fn(s.repo.UseTx(tx))
		})
	}
	return fn(s.repo)
}

// --- Capture Hooks ---

func (s *mistakesService) RecordJLPTQuestionAnswer(ctx context.Context, userID uuid.UUID, q StoredQuestion, sourceCtx MistakeSourceContext, isCorrect bool) error {
	now := s.now()
	logInput := MondaiAnswerLogInput{
		UserID:         userID,
		SourceType:     SourceJLPTQuestion,
		SourceContext:  sourceCtx,
		ItemKey:        q.ID.String(),
		LevelCode:      q.LevelCode,
		Section:        q.Section,
		MondaiType:     q.MondaiType,
		IsCorrect:      isCorrect,
		GrammarPointID: q.GrammarPointID,
		KanjiID:        q.KanjiID,
		KotobaID:       q.KotobaID,
		AnsweredAt:     now,
	}
	if isCorrect {
		return s.repo.InsertMondaiAnswerLog(ctx, logInput)
	}
	return s.execTx(ctx, func(repo MistakesRepository) error {
		if err := repo.InsertMondaiAnswerLog(ctx, logInput); err != nil {
			return err
		}
		return repo.UpsertMistake(ctx, userID, SourceJLPTQuestion, q.ID.String(), sourceCtx, q.LevelCode, string(q.Section), string(q.MondaiType), now)
	})
}

func (s *mistakesService) RecordLessonMistake(ctx context.Context, userID, questionID uuid.UUID) error {
	now := s.now()
	levelCode, _ := s.repo.GetLessonQuestionLevel(ctx, questionID)
	return s.repo.UpsertMistake(ctx, userID, SourceLessonQuestion, questionID.String(), ContextLesson, levelCode, "", "", now)
}

func (s *mistakesService) RecordListeningAnswer(ctx context.Context, userID, itemID uuid.UUID, levelCode string, itemType listening.ItemType, isCorrect bool) error {
	now := s.now()
	mondai, ok := MapListeningTypeToMondai(itemType)
	if !ok && isCorrect {
		return nil
	}
	logInput := MondaiAnswerLogInput{
		UserID:        userID,
		SourceType:    SourceListeningItem,
		SourceContext: ContextChoukai,
		ItemKey:       itemID.String(),
		LevelCode:     levelCode,
		Section:       SectionChoukai,
		MondaiType:    mondai,
		IsCorrect:     isCorrect,
		AnsweredAt:    now,
	}
	if ok && isCorrect {
		return s.repo.InsertMondaiAnswerLog(ctx, logInput)
	}
	if !ok && !isCorrect {
		return s.repo.UpsertMistake(ctx, userID, SourceListeningItem, itemID.String(), ContextChoukai, levelCode, string(SectionChoukai), string(mondai), now)
	}
	return s.execTx(ctx, func(repo MistakesRepository) error {
		if err := repo.InsertMondaiAnswerLog(ctx, logInput); err != nil {
			return err
		}
		return repo.UpsertMistake(ctx, userID, SourceListeningItem, itemID.String(), ContextChoukai, levelCode, string(SectionChoukai), string(mondai), now)
	})
}

func (s *mistakesService) RecordReadingAnswer(ctx context.Context, userID, questionID uuid.UUID, levelCode string, isCorrect bool) error {
	if isCorrect {
		return nil
	}
	return s.repo.UpsertMistake(ctx, userID, SourceReadingQuestion, questionID.String(), ContextDokkai, levelCode, string(SectionDokkai), "", s.now())
}

func (s *mistakesService) RecordGrammarStarAnswer(ctx context.Context, userID, grammarPointID, exampleID uuid.UUID, levelCode string, isCorrect bool) error {
	now := s.now()
	itemKey := grammarPointID.String() + ":" + exampleID.String()
	gpID := grammarPointID
	logInput := MondaiAnswerLogInput{
		UserID:         userID,
		SourceType:     SourceGrammarStar,
		SourceContext:  ContextBunpouStar,
		ItemKey:        itemKey,
		LevelCode:      levelCode,
		Section:        SectionBunpou,
		MondaiType:     MondaiNarabekae,
		IsCorrect:      isCorrect,
		GrammarPointID: &gpID,
		AnsweredAt:     now,
	}
	if isCorrect {
		return s.repo.InsertMondaiAnswerLog(ctx, logInput)
	}
	return s.execTx(ctx, func(repo MistakesRepository) error {
		if err := repo.InsertMondaiAnswerLog(ctx, logInput); err != nil {
			return err
		}
		return repo.UpsertMistake(ctx, userID, SourceGrammarStar, itemKey, ContextBunpouStar, levelCode, string(SectionBunpou), string(MondaiNarabekae), now)
	})
}

// --- Mistake Bank List / Archive ---

func (s *mistakesService) toListItem(ctx context.Context, m StoredMistakeItem) MistakeListItem {
	item := MistakeListItem{
		ID:                     m.ID,
		SourceType:             m.SourceType,
		SourceContext:          m.SourceContext,
		ItemKey:                m.ItemKey,
		Level:                  m.LevelCode,
		Section:                m.Section,
		MondaiType:             m.MondaiType,
		Status:                 m.Status,
		WrongCount:             m.WrongCount,
		ConsecutiveCorrectDays: m.ConsecutiveCorrectDays,
		LastWrongAt:            m.LastWrongAt,
		LastCorrectLocalDay:    m.LastCorrectLocalDay,
		MasteredAt:             m.MasteredAt,
		ArchivedAt:             m.ArchivedAt,
	}
	if payload, ok, err := s.repo.ResolveSourcePayload(ctx, m, s.storage); err == nil && ok {
		item.PromptPreview = payload.PromptText
		item.SourceTitle = payload.SourceTitle
	}
	return item
}

func (s *mistakesService) ListMistakes(ctx context.Context, userID uuid.UUID, f MistakeFilter) (MistakeListData, utils.PaginationMeta, error) {
	if st := strings.TrimSpace(f.Status); st != "" && !MistakeStatus(st).Valid() {
		return MistakeListData{}, utils.PaginationMeta{}, FieldErrors{"status": "Status harus active, mastered, atau archived."}
	}
	if src := strings.TrimSpace(f.SourceType); src != "" && !MistakeSourceType(src).Valid() {
		return MistakeListData{}, utils.PaginationMeta{}, FieldErrors{"source_type": "source_type tidak valid."}
	}

	counts, err := s.repo.GetMistakeCounts(ctx, userID)
	if err != nil {
		return MistakeListData{}, utils.PaginationMeta{}, err
	}
	rows, meta, err := s.repo.ListMistakes(ctx, userID, f)
	if err != nil {
		return MistakeListData{}, utils.PaginationMeta{}, err
	}
	items := make([]MistakeListItem, len(rows))
	for i, m := range rows {
		items[i] = s.toListItem(ctx, m)
	}
	return MistakeListData{Counts: counts, Items: items}, meta, nil
}

func (s *mistakesService) ArchiveMistake(ctx context.Context, userID, mistakeID uuid.UUID) (MistakeListItem, error) {
	now := s.now()
	m, err := s.repo.UpdateMistakeStatus(ctx, userID, mistakeID, MistakeStatusArchived, &now)
	if err != nil {
		return MistakeListItem{}, err
	}
	return s.toListItem(ctx, m), nil
}

func (s *mistakesService) UnarchiveMistake(ctx context.Context, userID, mistakeID uuid.UUID) (MistakeListItem, error) {
	m, err := s.repo.UpdateMistakeStatus(ctx, userID, mistakeID, MistakeStatusActive, nil)
	if err != nil {
		return MistakeListItem{}, err
	}
	return s.toListItem(ctx, m), nil
}

// --- Mistake Review Quiz ---

func (s *mistakesService) GetReviewSession(ctx context.Context, userID uuid.UUID, f MistakeFilter, limit int) (MistakeReviewSessionData, error) {
	if limit <= 0 {
		limit = DefaultMistakeReviewLimit
	}
	if limit > MaxMistakeReviewLimit {
		limit = MaxMistakeReviewLimit
	}
	rows, totalActive, err := s.repo.ListActiveMistakesForReview(ctx, userID, f, limit)
	if err != nil {
		return MistakeReviewSessionData{}, err
	}
	items := make([]MistakeReviewItem, 0, len(rows))
	for _, m := range rows {
		payload, ok, err := s.repo.ResolveSourcePayload(ctx, m, s.storage)
		if err != nil {
			return MistakeReviewSessionData{}, err
		}
		if !ok {
			continue
		}
		opts := payload.Options
		if opts == nil {
			opts = []MistakeReviewOption{}
		}
		items = append(items, MistakeReviewItem{
			MistakeID:              m.ID,
			SourceType:             m.SourceType,
			SourceContext:          m.SourceContext,
			Level:                  m.LevelCode,
			Section:                m.Section,
			MondaiType:             m.MondaiType,
			WrongCount:             m.WrongCount,
			ConsecutiveCorrectDays: m.ConsecutiveCorrectDays,
			LastCorrectLocalDay:    m.LastCorrectLocalDay,
			PromptText:             payload.PromptText,
			PromptHTML:             payload.PromptHTML,
			StimulusTitle:          payload.StimulusTitle,
			StimulusHTML:           payload.StimulusHTML,
			StimulusImageURL:       payload.StimulusImageURL,
			AudioURL:               payload.AudioURL,
			ImageURL:               payload.ImageURL,
			NarabekaeSlots:         payload.NarabekaeSlots,
			Options:                opts,
			GrammarStar:            payload.GrammarStar,
		})
	}
	session := MistakeReviewSessionData{
		TotalActive: totalActive,
		Items:       items,
	}
	if repo, ok := s.repo.(mistakeHistoryRepository); ok && len(items) > 0 {
		ids := make([]uuid.UUID, 0, len(items))
		for _, item := range items {
			ids = append(ids, item.MistakeID)
		}
		id, err := repo.createReviewSession(ctx, userID, ids)
		if err != nil {
			return MistakeReviewSessionData{}, err
		}
		session.SessionID = &id
	}
	return session, nil
}

func (s *mistakesService) SubmitReviewAnswer(ctx context.Context, userID, mistakeID uuid.UUID, req SubmitMistakeReviewRequest) (SubmitMistakeReviewData, error) {
	now := s.now()
	var out SubmitMistakeReviewData
	replayed := false

	err := s.execTx(ctx, func(repo MistakesRepository) error {
		var total int
		var answers map[string]SubmitMistakeReviewData
		history, tracksSession := repo.(mistakeHistoryRepository)
		tracksSession = tracksSession && req.SessionID != nil
		if tracksSession {
			var err error
			total, answers, err = history.lockReviewSession(ctx, userID, *req.SessionID, mistakeID)
			if err != nil {
				return err
			}
			if saved, ok := answers[mistakeID.String()]; ok {
				out, replayed = saved, true
				return nil
			}
		}
		m, err := repo.GetMistake(ctx, userID, mistakeID)
		if err != nil {
			return err
		}
		payload, ok, err := repo.ResolveSourcePayload(ctx, m, s.storage)
		if err != nil {
			return err
		}
		if !ok {
			return ErrNotFound
		}

		isCorrect := false
		var correctIdxPtr *int16
		expectedTokens := []string{}

		if m.SourceType == SourceGrammarStar {
			if len(req.PlacedTokens) != 4 {
				return FieldErrors{"placed_tokens": "placed_tokens harus berisi tepat 4 token."}
			}
			expectedTokens = payload.ExpectedTokens
			isCorrect = len(payload.ExpectedTokens) == 4
			if isCorrect {
				for i := 0; i < 4; i++ {
					if strings.TrimSpace(req.PlacedTokens[i]) != strings.TrimSpace(payload.ExpectedTokens[i]) {
						isCorrect = false
						break
					}
				}
			}
		} else {
			if req.SelectedIndex == nil {
				return FieldErrors{"selected_index": "selected_index wajib diisi."}
			}
			if int(*req.SelectedIndex) < 0 || int(*req.SelectedIndex) >= len(payload.Options) {
				return FieldErrors{"selected_index": "selected_index di luar jangkauan opsi."}
			}
			isCorrect = *req.SelectedIndex == payload.CorrectIndex
			ci := payload.CorrectIndex
			correctIdxPtr = &ci
		}

		tz, err := repo.GetUserTimezone(ctx, userID)
		if err != nil {
			return err
		}
		localDay, _, _ := activity.LocalDay(now, tz)
		todayStr := localDay.UTC().Format("2006-01-02")

		eval := EvaluateMistakeReview(m, isCorrect, todayStr, now)
		if err := repo.ApplyMistakeReviewResult(ctx, m.ID, eval); err != nil {
			return err
		}

		script := payload.AudioScript
		if script == nil {
			script = []listening.ScriptTurn{}
		}
		out = SubmitMistakeReviewData{
			MistakeID:              m.ID,
			SourceType:             m.SourceType,
			IsCorrect:              isCorrect,
			CorrectIndex:           correctIdxPtr,
			ExpectedTokens:         expectedTokens,
			ExplanationHTML:        payload.ExplanationHTML,
			AudioScript:            script,
			Status:                 eval.NewStatus,
			ConsecutiveCorrectDays: eval.NewConsecutiveCorrectDays,
			Graduated:              eval.Graduated,
			SameDayRepeat:          eval.SameDayRepeat,
		}
		if tracksSession {
			answers[mistakeID.String()] = out
			return history.recordSessionAnswer(ctx, userID, *req.SessionID, total, answers, now)
		}
		return nil
	})
	if err != nil {
		return SubmitMistakeReviewData{}, err
	}

	// Award daily practice XP (idempotent per mistake item per logical day)
	if s.activity != nil && !replayed {
		refID := mistakeID
		xpRes, recErr := s.activity.Record(ctx, activity.RecordInput{
			UserID:          userID,
			Kind:            activity.KindMistakeReview,
			RefID:           &refID,
			XP:              XPMistakeReview,
			IdempotencyKey:  fmt.Sprintf("mistake_review:%s", mistakeID.String()),
			DedupByLocalDay: true,
			OccurredAt:      now,
		})
		if recErr == nil {
			out.XPAwarded = xpRes.XPAwarded
			out.TodayXP = xpRes.TodayXP
			out.DailyXPGoal = xpRes.DailyXPGoal
			out.CurrentStreak = xpRes.CurrentStreak
		}
	}
	return out, nil
}

// --- Weakness Analysis ---

func (s *mistakesService) GetWeaknessAnalysis(ctx context.Context, userID uuid.UUID, level string) (WeaknessAnalysisData, error) {
	normLvl := NormalizeLevelCode(level)
	if normLvl != "" {
		if _, ok := BlueprintForLevel(normLvl); !ok {
			return WeaknessAnalysisData{}, FieldErrors{"level": "Level JLPT harus N5, N4, N3, N2, atau N1."}
		}
	}

	counts, err := s.repo.GetMondaiAccuracyCounts(ctx, userID, normLvl)
	if err != nil {
		return WeaknessAnalysisData{}, err
	}
	recs, err := s.repo.GetWeaknessRecommendations(ctx, userID, normLvl)
	if err != nil {
		return WeaknessAnalysisData{}, err
	}
	if recs == nil {
		recs = []WeaknessRecommendation{}
	}

	return BuildWeaknessAnalysis(normLvl, counts, recs), nil
}

// BuildWeaknessAnalysis is pure and directly unit-testable.
func BuildWeaknessAnalysis(level string, counts []MondaiRawCount, recs []WeaknessRecommendation) WeaknessAnalysisData {
	byMondai := make(map[MondaiType]MondaiRawCount, len(counts))
	totalLogged := 0
	totalCorrect := 0
	for _, c := range counts {
		byMondai[c.MondaiType] = c
		totalLogged += c.TotalAnswers
		totalCorrect += c.CorrectAnswers
	}

	overallPct := 0.0
	if totalLogged > 0 {
		overallPct = math.Round(float64(totalCorrect)*1000.0/float64(totalLogged)) / 10.0
	}

	sectionOrder := []Section{SectionMojiGoi, SectionBunpou, SectionDokkai, SectionChoukai}
	grouped := make(map[Section][]MondaiAccuracyStat, 4)
	weakest := make([]MondaiAccuracyStat, 0)

	for _, spec := range OfficialMondaiSpecs {
		if level != "" {
			inLevel := false
			for _, l := range spec.Levels {
				if l == level {
					inLevel = true
					break
				}
			}
			if !inLevel {
				continue
			}
		}
		c := byMondai[spec.Type]
		pct := 0.0
		if c.TotalAnswers > 0 {
			pct = math.Round(float64(c.CorrectAnswers)*1000.0/float64(c.TotalAnswers)) / 10.0
		}
		stat := MondaiAccuracyStat{
			MondaiType:     spec.Type,
			Label:          spec.Label,
			JapaneseName:   spec.JapaneseName,
			Section:        spec.Section,
			TotalAnswers:   c.TotalAnswers,
			CorrectAnswers: c.CorrectAnswers,
			AccuracyPct:    pct,
			SufficientData: c.TotalAnswers >= MinWeaknessAnswersThreshold,
		}
		grouped[spec.Section] = append(grouped[spec.Section], stat)
		if stat.SufficientData {
			weakest = append(weakest, stat)
		}
	}

	sort.Slice(weakest, func(i, j int) bool {
		if weakest[i].AccuracyPct != weakest[j].AccuracyPct {
			return weakest[i].AccuracyPct < weakest[j].AccuracyPct
		}
		return weakest[i].TotalAnswers > weakest[j].TotalAnswers
	})

	sections := make([]SectionAnalysisGroup, 0, 4)
	for _, sec := range sectionOrder {
		if list := grouped[sec]; len(list) > 0 {
			sections = append(sections, SectionAnalysisGroup{
				Section: sec,
				Mondai:  list,
			})
		}
	}

	sort.SliceStable(recs, func(i, j int) bool {
		return recs[i].WrongCount > recs[j].WrongCount
	})

	return WeaknessAnalysisData{
		Level:               level,
		MinAnswersThreshold: MinWeaknessAnswersThreshold,
		TotalLoggedAnswers:  totalLogged,
		OverallAccuracyPct:  overallPct,
		Sections:            sections,
		WeakestMondai:       weakest,
		Recommendations:     recs,
	}
}
