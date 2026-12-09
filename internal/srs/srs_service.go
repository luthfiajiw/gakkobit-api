package srs

import (
	"context"
	"fmt"
	"math"
	"time"

	"nihon-no-hikari-api/internal/activity"
	"nihon-no-hikari-api/pkg/db"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

type ActivityService interface {
	activity.Recorder
	GetToday(ctx context.Context, userID uuid.UUID) (activity.TodaySummary, error)
}

type Service interface {
	GetSummary(ctx context.Context, userID uuid.UUID) (Summary, error)
	GetSession(ctx context.Context, userID uuid.UUID) (SessionData, error)
	GetStats(ctx context.Context, userID uuid.UUID) (StatsData, error)
	SubmitReview(ctx context.Context, userID uuid.UUID, req SubmitReviewRequest) (SubmitReviewData, error)
	GetTopicStatus(ctx context.Context, userID, topicID uuid.UUID) (TopicEnrollmentStatus, error)
	Enroll(ctx context.Context, userID uuid.UUID, req EnrollRequest) (EnrollmentStatus, error)
	EnrollTopic(ctx context.Context, userID, topicID uuid.UUID) (TopicEnrollmentStatus, error)
	ResetTopic(ctx context.Context, userID, topicID uuid.UUID) error
}

type service struct {
	tx            db.WithTx
	repo          Repository
	scheduler     Scheduler
	activity      ActivityService
	levelAccess   LevelAccessChecker
	kanjiSets     KanjiSetResolver
	grammarTopics GrammarTopicResolver
	clock         func() time.Time
}

func NewService(
	tx db.WithTx,
	repo Repository,
	scheduler Scheduler,
	activitySvc ActivityService,
	levelAccess LevelAccessChecker,
	kanjiSets ...KanjiSetResolver,
) Service {
	var kanjiResolver KanjiSetResolver
	if len(kanjiSets) > 0 {
		kanjiResolver = kanjiSets[0]
	}
	return NewServiceWithResolvers(tx, repo, scheduler, activitySvc, levelAccess, kanjiResolver, nil)
}

func NewServiceWithResolvers(
	tx db.WithTx,
	repo Repository,
	scheduler Scheduler,
	activitySvc ActivityService,
	levelAccess LevelAccessChecker,
	kanjiSets KanjiSetResolver,
	grammarTopics GrammarTopicResolver,
) Service {
	if scheduler == nil {
		scheduler = NewScheduler()
	}
	if levelAccess == nil {
		levelAccess = AllowAllLevelAccess{}
	}
	return &service{
		tx:            tx,
		repo:          repo,
		scheduler:     scheduler,
		activity:      activitySvc,
		levelAccess:   levelAccess,
		kanjiSets:     kanjiSets,
		grammarTopics: grammarTopics,
		clock:         time.Now,
	}
}

func (s *service) now() time.Time {
	if s.clock != nil {
		return s.clock().UTC()
	}
	return time.Now().UTC()
}

func (s *service) execTx(ctx context.Context, fn func(repo Repository) error) error {
	if s.tx != nil {
		return s.tx.Exec(ctx, func(tx pgx.Tx) error {
			return fn(s.repo.UseTx(tx))
		})
	}
	return fn(s.repo)
}

func (s *service) GetSummary(ctx context.Context, userID uuid.UUID) (Summary, error) {
	cfg, err := s.repo.GetUserConfig(ctx, userID)
	if err != nil {
		return Summary{}, err
	}
	_, dayStartUTC, dayEndUTC := activity.LocalDay(s.now(), cfg.Timezone)
	return s.repo.GetSummary(ctx, userID, dayStartUTC, dayEndUTC, cfg.DailyNewLimit)
}

func (s *service) GetSession(ctx context.Context, userID uuid.UUID) (SessionData, error) {
	now := s.now()
	cfg, err := s.repo.GetUserConfig(ctx, userID)
	if err != nil {
		return SessionData{}, err
	}
	_, dayStartUTC, dayEndUTC := activity.LocalDay(now, cfg.Timezone)

	summary, err := s.repo.GetSummary(ctx, userID, dayStartUTC, dayEndUTC, cfg.DailyNewLimit)
	if err != nil {
		return SessionData{}, err
	}

	rows, err := s.repo.GetSessionCards(ctx, userID, dayEndUTC, MaxSessionBatch, summary.NewAvailableCount)
	if err != nil {
		return SessionData{}, err
	}

	cards := make([]SessionCard, 0, len(rows))
	dueInBatch := 0
	newInBatch := 0
	for _, row := range rows {
		isNew := row.IntroducedAt == nil
		if isNew {
			newInBatch++
		} else {
			dueInBatch++
		}
		furigana := row.Furigana
		if furigana == nil {
			furigana = make([]Furigana, 0)
		}
		itemType := row.ItemType
		if itemType == "" {
			itemType = ItemTypeVocabulary
		}
		sourceType := row.SourceType
		if sourceType == "" {
			sourceType = SourceTypeKotobaTopic
		}
		card := SessionCard{
			ItemType:         itemType,
			ItemID:           row.ItemID,
			SourceType:       sourceType,
			SourceID:         row.SourceID,
			TopicTitle:       row.TopicTitle,
			Level:            row.Level,
			IsNew:            isNew,
			State:            row.CardState.State,
			Kanji:            row.Kanji,
			Hiragana:         row.Hiragana,
			Furigana:         furigana,
			Romaji:           row.Romaji,
			Translation:      row.Translation,
			Example:          row.Example,
			Type:             row.Type,
			KanjiCard:        row.KanjiCard,
			GrammarCard:      row.GrammarCard,
			DueAt:            row.CardState.DueAt.UTC(),
			PreviewIntervals: s.scheduler.PreviewIntervals(row.CardState, now),
		}
		if card.KanjiCard != nil {
			if card.KanjiCard.MeaningsID == nil {
				card.KanjiCard.MeaningsID = make([]string, 0)
			}
			if card.KanjiCard.Onyomi == nil {
				card.KanjiCard.Onyomi = make([]string, 0)
			}
			if card.KanjiCard.Kunyomi == nil {
				card.KanjiCard.Kunyomi = make([]string, 0)
			}
			if card.KanjiCard.Examples == nil {
				card.KanjiCard.Examples = make([]KanjiCardExample, 0)
			}
		}
		if card.GrammarCard != nil {
			if card.GrammarCard.Formula == nil {
				card.GrammarCard.Formula = make([]string, 0)
			}
			if card.GrammarCard.ExampleFurigana == nil {
				card.GrammarCard.ExampleFurigana = make([]Furigana, 0)
			}
		}
		if itemType == ItemTypeVocabulary {
			card.VocabularyID = row.ItemID
			card.TopicID = row.SourceID
		}
		cards = append(cards, card)
	}

	return SessionData{
		Cards:        cards,
		DueRemaining: max(summary.DueCount-dueInBatch, 0),
		NewRemaining: max(summary.NewAvailableCount-newInBatch, 0),
		SessionTotal: len(cards),
	}, nil
}

func (s *service) SubmitReview(ctx context.Context, userID uuid.UUID, req SubmitReviewRequest) (SubmitReviewData, error) {
	if err := req.Validate(); err != nil {
		return SubmitReviewData{}, fmt.Errorf("%w: %v", ErrInvalidReviewInput, err)
	}

	now := s.now()

	// Fast path for idempotent retries before taking a card lock.
	if existing, err := s.repo.FindReviewLogByIdempotency(ctx, userID, req.IdempotencyKey); err != nil {
		return SubmitReviewData{}, err
	} else if existing != nil {
		return s.buildIdempotentReviewResponse(ctx, userID, req.ItemType, req.ItemID, existing)
	}

	var (
		existingLog *ReviewLog
		nextState   CardState
		wasNew      bool
		wasDueToday bool
		localDayStr string
	)

	err := s.execTx(ctx, func(repo Repository) error {
		cfg, err := repo.GetUserConfig(ctx, userID)
		if err != nil {
			return err
		}

		card, err := repo.LockCardForReview(ctx, userID, req.ItemType, req.ItemID)
		if err != nil {
			return err
		}

		// Re-check idempotency under lock to make concurrent duplicate requests race-free.
		existing, err := repo.FindReviewLogByIdempotency(ctx, userID, req.IdempotencyKey)
		if err != nil {
			return err
		}
		if existing != nil {
			existingLog = existing
			return nil
		}

		if !card.SourceActive || !card.SourceVisible {
			return ErrCardSuspended
		}
		if card.LevelID != uuid.Nil {
			allowed, err := s.levelAccess.CanAccessLevel(ctx, userID, card.LevelID)
			if err != nil {
				return err
			}
			if !allowed {
				return ErrLevelAccessRequired
			}
		}

		localDate, _, dayEndUTC := activity.LocalDay(now, cfg.Timezone)
		localDayStr = localDate.Format("2006-01-02")
		wasNew = card.IntroducedAt == nil
		wasDueToday = card.IntroducedAt != nil && card.CardState.DueAt.Before(dayEndUTC)

		scheduled, err := s.scheduler.Review(card.CardState, req.Rating, now)
		if err != nil {
			return err
		}
		nextState = scheduled

		itemID := req.ItemID
		reviewLog := ReviewLog{
			ID:              uuid.New(),
			UserID:          userID,
			ItemType:        req.ItemType,
			ItemID:          &itemID,
			Rating:          req.Rating,
			StateBefore:     card.CardState.State,
			StateAfter:      nextState.State,
			StabilityAfter:  nextState.Stability,
			DifficultyAfter: nextState.Difficulty,
			ScheduledDays:   nextState.ScheduledDays,
			DurationMs:      req.DurationMs,
			ReviewedAt:      now,
			IdempotencyKey:  req.IdempotencyKey,
		}

		return repo.UpdateCardAndInsertLog(ctx, userID, req.ItemType, req.ItemID, nextState, now, reviewLog)
	})
	if err != nil {
		return SubmitReviewData{}, err
	}

	if existingLog != nil {
		return s.buildIdempotentReviewResponse(ctx, userID, req.ItemType, req.ItemID, existingLog)
	}

	var (
		xpAwarded     int16
		todayXP       int
		dailyXPGoal   int
		currentStreak int
	)

	if s.activity != nil {
		itemRef := req.ItemID
		// Deduplicate both srs_new and srs_review per (user_id, item, local_day)
		// so pressing Again repeatedly on a new or due card never farms XP.
		// Keep legacy key format "srs:<id>:<day>" for vocabulary items for seamless rollout.
		xpKey := fmt.Sprintf("srs:%s:%s", req.ItemID.String(), localDayStr)
		if req.ItemType != ItemTypeVocabulary {
			xpKey = fmt.Sprintf("srs:%s:%s:%s", req.ItemType, req.ItemID.String(), localDayStr)
		}
		switch {
		case wasNew:
			res, recErr := s.activity.Record(ctx, activity.RecordInput{
				UserID:         userID,
				Kind:           activity.KindSRSNew,
				RefID:          &itemRef,
				XP:             activity.XPSRSNew,
				IdempotencyKey: xpKey,
				OccurredAt:     now,
			})
			if recErr != nil {
				return SubmitReviewData{}, recErr
			}
			xpAwarded = res.XPAwarded
			todayXP = res.TodayXP
			dailyXPGoal = res.DailyXPGoal
			currentStreak = res.CurrentStreak
		case wasDueToday:
			res, recErr := s.activity.Record(ctx, activity.RecordInput{
				UserID:         userID,
				Kind:           activity.KindSRSReview,
				RefID:          &itemRef,
				XP:             activity.XPSRSReview,
				IdempotencyKey: xpKey,
				OccurredAt:     now,
			})
			if recErr != nil {
				return SubmitReviewData{}, recErr
			}
			xpAwarded = res.XPAwarded
			todayXP = res.TodayXP
			dailyXPGoal = res.DailyXPGoal
			currentStreak = res.CurrentStreak
		default:
			today, todayErr := s.activity.GetToday(ctx, userID)
			if todayErr != nil {
				return SubmitReviewData{}, todayErr
			}
			todayXP = today.XPToday
			dailyXPGoal = today.DailyXPGoal
			currentStreak = today.CurrentStreak
		}
	}

	requeue := req.Rating == RatingAgain || nextState.DueAt.Sub(now) <= RequeueWindow

	var vocabID uuid.UUID
	if req.ItemType == ItemTypeVocabulary {
		vocabID = req.ItemID
	}

	return SubmitReviewData{
		ItemType:         req.ItemType,
		ItemID:           req.ItemID,
		VocabularyID:     vocabID,
		Rating:           req.Rating,
		State:            nextState.State,
		Stability:        nextState.Stability,
		Difficulty:       nextState.Difficulty,
		ScheduledDays:    nextState.ScheduledDays,
		NextDueAt:        nextState.DueAt.UTC(),
		RequeueInSession: requeue,
		XPAwarded:        xpAwarded,
		TodayXP:          todayXP,
		DailyXPGoal:      dailyXPGoal,
		CurrentStreak:    currentStreak,
	}, nil
}

func (s *service) buildIdempotentReviewResponse(ctx context.Context, userID uuid.UUID, fallbackItemType ItemType, fallbackItemID uuid.UUID, log *ReviewLog) (SubmitReviewData, error) {
	itemType := fallbackItemType
	if log.ItemType != "" {
		itemType = log.ItemType
	}
	if itemType == "" {
		itemType = ItemTypeVocabulary
	}
	itemID := fallbackItemID
	if log.ItemID != nil {
		itemID = *log.ItemID
	}
	var vocabID uuid.UUID
	if itemType == ItemTypeVocabulary {
		vocabID = itemID
	}
	nextDueAt := log.ReviewedAt.UTC().Add(time.Duration(log.ScheduledDays) * 24 * time.Hour)
	if log.CurrentDueAt != nil {
		nextDueAt = log.CurrentDueAt.UTC()
	}
	requeue := log.Rating == RatingAgain || nextDueAt.Sub(log.ReviewedAt.UTC()) <= RequeueWindow

	var todayXP, dailyXPGoal, currentStreak int
	if s.activity != nil {
		today, err := s.activity.GetToday(ctx, userID)
		if err != nil {
			return SubmitReviewData{}, err
		}
		todayXP = today.XPToday
		dailyXPGoal = today.DailyXPGoal
		currentStreak = today.CurrentStreak
	}

	return SubmitReviewData{
		ItemType:         itemType,
		ItemID:           itemID,
		VocabularyID:     vocabID,
		Rating:           log.Rating,
		State:            log.StateAfter,
		Stability:        log.StabilityAfter,
		Difficulty:       log.DifficultyAfter,
		ScheduledDays:    log.ScheduledDays,
		NextDueAt:        nextDueAt,
		RequeueInSession: requeue,
		XPAwarded:        0,
		TodayXP:          todayXP,
		DailyXPGoal:      dailyXPGoal,
		CurrentStreak:    currentStreak,
	}, nil
}

func (s *service) GetTopicStatus(ctx context.Context, userID, topicID uuid.UUID) (TopicEnrollmentStatus, error) {
	topic, err := s.repo.GetTopicInfo(ctx, topicID)
	if err != nil {
		return TopicEnrollmentStatus{}, err
	}
	if topic.LevelID != uuid.Nil {
		allowed, err := s.levelAccess.CanAccessLevel(ctx, userID, topic.LevelID)
		if err != nil {
			return TopicEnrollmentStatus{}, err
		}
		if !allowed {
			return TopicEnrollmentStatus{}, ErrLevelAccessRequired
		}
	}
	cfg, err := s.repo.GetUserConfig(ctx, userID)
	if err != nil {
		return TopicEnrollmentStatus{}, err
	}
	_, _, dayEndUTC := activity.LocalDay(s.now(), cfg.Timezone)
	return s.repo.GetTopicStatus(ctx, userID, topicID, dayEndUTC)
}

func (s *service) Enroll(ctx context.Context, userID uuid.UUID, req EnrollRequest) (EnrollmentStatus, error) {
	if err := req.Validate(); err != nil {
		return EnrollmentStatus{}, fmt.Errorf("%w: %v", ErrInvalidEnrollmentInput, err)
	}

	switch req.SourceType {
	case SourceTypeKotobaTopic:
		status, err := s.EnrollTopic(ctx, userID, req.SourceID)
		if err != nil {
			return EnrollmentStatus{}, err
		}
		return EnrollmentStatus{
			SourceType:    SourceTypeKotobaTopic,
			SourceID:      status.TopicID,
			Enrolled:      status.Enrolled,
			EnrolledAt:    status.EnrolledAt,
			TotalCards:    status.TotalCards,
			NewCards:      status.NewCards,
			LearningCards: status.LearningCards,
			ReviewCards:   status.ReviewCards,
			MasteredCards: status.MasteredCards,
			DueCards:      status.DueCards,
		}, nil
	case SourceTypeKanjiSet:
		if s.kanjiSets == nil {
			return EnrollmentStatus{}, ErrSourceTypeNotSupported
		}
		setInfo, err := s.kanjiSets.ResolveKanjiSet(ctx, req.SourceID)
		if err != nil {
			return EnrollmentStatus{}, err
		}
		allowed, err := s.levelAccess.CanAccessLevel(ctx, userID, setInfo.LevelID)
		if err != nil {
			return EnrollmentStatus{}, err
		}
		if !allowed {
			return EnrollmentStatus{}, ErrLevelAccessRequired
		}
		cfg, err := s.repo.GetUserConfig(ctx, userID)
		if err != nil {
			return EnrollmentStatus{}, err
		}
		_, _, dayEndUTC := activity.LocalDay(s.now(), cfg.Timezone)

		var status EnrollmentStatus
		err = s.execTx(ctx, func(repo Repository) error {
			if err := repo.EnrollKanjiSet(ctx, userID, setInfo.SetID, setInfo.KanjiIDs); err != nil {
				return err
			}
			var err error
			status, err = repo.GetKanjiSetStatus(ctx, userID, setInfo.SetID, dayEndUTC)
			return err
		})
		if err != nil {
			return EnrollmentStatus{}, err
		}
		return status, nil
	case SourceTypeGrammarTopic:
		if s.grammarTopics == nil {
			return EnrollmentStatus{}, ErrSourceTypeNotSupported
		}
		topicInfo, err := s.grammarTopics.ResolveGrammarTopic(ctx, req.SourceID)
		if err != nil {
			return EnrollmentStatus{}, err
		}
		allowed, err := s.levelAccess.CanAccessLevel(ctx, userID, topicInfo.LevelID)
		if err != nil {
			return EnrollmentStatus{}, err
		}
		if !allowed {
			return EnrollmentStatus{}, ErrLevelAccessRequired
		}
		cfg, err := s.repo.GetUserConfig(ctx, userID)
		if err != nil {
			return EnrollmentStatus{}, err
		}
		_, _, dayEndUTC := activity.LocalDay(s.now(), cfg.Timezone)

		var status EnrollmentStatus
		err = s.execTx(ctx, func(repo Repository) error {
			if err := repo.EnrollGrammarTopic(ctx, userID, topicInfo.TopicID, topicInfo.PointIDs); err != nil {
				return err
			}
			var err error
			status, err = repo.GetGrammarTopicStatus(ctx, userID, topicInfo.TopicID, dayEndUTC)
			return err
		})
		if err != nil {
			return EnrollmentStatus{}, err
		}
		return status, nil
	default:
		return EnrollmentStatus{}, ErrInvalidEnrollmentInput
	}
}

func (s *service) EnrollTopic(ctx context.Context, userID, topicID uuid.UUID) (TopicEnrollmentStatus, error) {
	topic, err := s.repo.GetTopicInfo(ctx, topicID)
	if err != nil {
		return TopicEnrollmentStatus{}, err
	}
	if !topic.IsActive || !topic.IsVisible {
		return TopicEnrollmentStatus{}, ErrTopicNotFound
	}

	allowed, err := s.levelAccess.CanAccessLevel(ctx, userID, topic.LevelID)
	if err != nil {
		return TopicEnrollmentStatus{}, err
	}
	if !allowed {
		return TopicEnrollmentStatus{}, ErrLevelAccessRequired
	}

	cfg, err := s.repo.GetUserConfig(ctx, userID)
	if err != nil {
		return TopicEnrollmentStatus{}, err
	}
	_, _, dayEndUTC := activity.LocalDay(s.now(), cfg.Timezone)

	var status TopicEnrollmentStatus
	err = s.execTx(ctx, func(repo Repository) error {
		if err := repo.EnrollTopic(ctx, userID, topicID); err != nil {
			return err
		}
		var err error
		status, err = repo.GetTopicStatus(ctx, userID, topicID, dayEndUTC)
		return err
	})
	if err != nil {
		return TopicEnrollmentStatus{}, err
	}
	return status, nil
}

func (s *service) ResetTopic(ctx context.Context, userID, topicID uuid.UUID) error {
	return s.execTx(ctx, func(repo Repository) error {
		return repo.ResetTopic(ctx, userID, topicID)
	})
}

func (s *service) GetStats(ctx context.Context, userID uuid.UUID) (StatsData, error) {
	rows, err := s.repo.GetMasteryByLevel(ctx, userID)
	if err != nil {
		return StatsData{}, err
	}

	byCode := make(map[string]LevelMastery, len(rows))
	for _, r := range rows {
		byCode[r.LevelCode] = r
	}
	mastery := make([]LevelMastery, 0, len(rows))
	for _, code := range CanonicalJLPTLevels {
		if m, ok := byCode[code]; ok {
			mastery = append(mastery, m)
		}
	}

	since := s.now().Add(-30 * 24 * time.Hour)
	totalReviews, correctReviews, err := s.repo.GetAccuracySince(ctx, userID, since)
	if err != nil {
		return StatsData{}, err
	}

	var accuracyPercent float64
	if totalReviews > 0 {
		accuracyPercent = math.Round(float64(correctReviews)*1000.0/float64(totalReviews)) / 10.0
	}

	return StatsData{
		MasteryByLevel: mastery,
		Accuracy30d: Accuracy30d{
			TotalReviews:    totalReviews,
			CorrectReviews:  correctReviews,
			AccuracyPercent: accuracyPercent,
		},
	}, nil
}
