package srs

import (
	"context"
	"errors"
	"testing"
	"time"

	"nihon-no-hikari-api/internal/activity"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

type stubLevelAccess struct {
	allow bool
	err   error
}

func (s stubLevelAccess) CanAccessLevel(context.Context, uuid.UUID, uuid.UUID) (bool, error) {
	return s.allow, s.err
}

type stubStorage struct{ base string }

func (s stubStorage) PublicURL(bucket, path string) string {
	if bucket == "" || path == "" {
		return ""
	}
	return s.base + "/" + bucket + "/" + path
}

type stubActivity struct {
	recordedKeys map[string]bool
	todayXP      int
	dailyGoal    int
	streak       int
	calls        []activity.RecordInput
}

func newStubActivity() *stubActivity {
	return &stubActivity{
		recordedKeys: make(map[string]bool),
		dailyGoal:    20,
		streak:       1,
	}
}

func (a *stubActivity) Record(_ context.Context, input activity.RecordInput) (activity.RecordResult, error) {
	a.calls = append(a.calls, input)
	if a.recordedKeys[input.IdempotencyKey] {
		return activity.RecordResult{
			Recorded:      false,
			XPAwarded:     0,
			TodayXP:       a.todayXP,
			DailyXPGoal:   a.dailyGoal,
			CurrentStreak: a.streak,
		}, nil
	}
	a.recordedKeys[input.IdempotencyKey] = true
	a.todayXP += int(input.XP)
	return activity.RecordResult{
		Recorded:      true,
		XPAwarded:     input.XP,
		TodayXP:       a.todayXP,
		DailyXPGoal:   a.dailyGoal,
		CurrentStreak: a.streak,
	}, nil
}

func (a *stubActivity) GetToday(_ context.Context, _ uuid.UUID) (activity.TodaySummary, error) {
	return activity.TodaySummary{
		XPToday:       a.todayXP,
		DailyXPGoal:   a.dailyGoal,
		CurrentStreak: a.streak,
	}, nil
}

type mockSRSRepo struct {
	cfg            UserSRSConfig
	topics         map[uuid.UUID]TopicInfo
	cards          map[uuid.UUID]LockedCard
	logs           map[string]ReviewLog
	rows           []SessionCardRow
	summary        Summary
	status         TopicEnrollmentStatus
	resetOK        bool
	masteryRows    []LevelMastery
	totalReviews   int
	correctReviews int
	accuracySince  time.Time
}

func newMockSRSRepo() *mockSRSRepo {
	return &mockSRSRepo{
		cfg:    UserSRSConfig{Timezone: "Asia/Jakarta", DailyNewLimit: 10},
		topics: make(map[uuid.UUID]TopicInfo),
		cards:  make(map[uuid.UUID]LockedCard),
		logs:   make(map[string]ReviewLog),
	}
}

func (m *mockSRSRepo) UseTx(pgx.Tx) Repository { return m }

func (m *mockSRSRepo) GetUserConfig(context.Context, uuid.UUID) (UserSRSConfig, error) {
	return m.cfg, nil
}

func (m *mockSRSRepo) GetTopicInfo(_ context.Context, topicID uuid.UUID) (TopicInfo, error) {
	info, ok := m.topics[topicID]
	if !ok {
		return TopicInfo{}, ErrTopicNotFound
	}
	return info, nil
}

func (m *mockSRSRepo) EnrollTopic(_ context.Context, _, topicID uuid.UUID) error {
	now := time.Now().UTC()
	m.status = TopicEnrollmentStatus{TopicID: topicID, Enrolled: true, EnrolledAt: &now, TotalCards: 5, NewCards: 5}
	return nil
}

func (m *mockSRSRepo) ResetTopic(context.Context, uuid.UUID, uuid.UUID) error {
	m.resetOK = true
	return nil
}

func (m *mockSRSRepo) GetTopicStatus(_ context.Context, _, topicID uuid.UUID, _ time.Time) (TopicEnrollmentStatus, error) {
	if m.status.TopicID == uuid.Nil {
		return TopicEnrollmentStatus{TopicID: topicID}, nil
	}
	return m.status, nil
}

func (m *mockSRSRepo) GetSummary(context.Context, uuid.UUID, time.Time, time.Time, int) (Summary, error) {
	return m.summary, nil
}

func (m *mockSRSRepo) GetSessionCards(context.Context, uuid.UUID, time.Time, int, int) ([]SessionCardRow, error) {
	return m.rows, nil
}

func (m *mockSRSRepo) FindReviewLogByIdempotency(_ context.Context, _ uuid.UUID, key string) (*ReviewLog, error) {
	l, ok := m.logs[key]
	if !ok {
		return nil, nil
	}
	if card, exists := m.cards[*l.VocabularyID]; exists {
		due := card.CardState.DueAt
		l.CurrentDueAt = &due
	}
	return &l, nil
}

func (m *mockSRSRepo) LockCardForReview(_ context.Context, _, vocabID uuid.UUID) (LockedCard, error) {
	c, ok := m.cards[vocabID]
	if !ok {
		return LockedCard{}, ErrCardNotFound
	}
	return c, nil
}

func (m *mockSRSRepo) UpdateCardAndInsertLog(_ context.Context, _, vocabID uuid.UUID, next CardState, introducedAt time.Time, log ReviewLog) error {
	c := m.cards[vocabID]
	c.CardState = next
	if c.IntroducedAt == nil {
		t := introducedAt
		c.IntroducedAt = &t
	}
	m.cards[vocabID] = c
	m.logs[log.IdempotencyKey] = log
	return nil
}

func (m *mockSRSRepo) GetMasteryByLevel(context.Context, uuid.UUID) ([]LevelMastery, error) {
	return m.masteryRows, nil
}

func (m *mockSRSRepo) GetAccuracySince(_ context.Context, _ uuid.UUID, since time.Time) (int, int, error) {
	m.accuracySince = since
	return m.totalReviews, m.correctReviews, nil
}

func TestSRSServiceEnrollChecksLevelAccessAndTopicVisibility(t *testing.T) {
	userID := uuid.New()
	topicID := uuid.New()
	levelID := uuid.New()
	repo := newMockSRSRepo()
	repo.topics[topicID] = TopicInfo{ID: topicID, LevelID: levelID, IsActive: true, IsVisible: true}

	t.Run("denied by LevelAccessChecker returns ErrLevelAccessRequired", func(t *testing.T) {
		svc := NewService(nil, repo, nil, nil, nil, stubLevelAccess{allow: false})
		_, err := svc.EnrollTopic(context.Background(), userID, topicID)
		if !errors.Is(err, ErrLevelAccessRequired) {
			t.Fatalf("expected ErrLevelAccessRequired, got %v", err)
		}
	})

	t.Run("hidden topic returns ErrTopicNotFound", func(t *testing.T) {
		hiddenID := uuid.New()
		repo.topics[hiddenID] = TopicInfo{ID: hiddenID, LevelID: levelID, IsActive: true, IsVisible: false}
		svc := NewService(nil, repo, nil, nil, nil, nil)
		_, err := svc.EnrollTopic(context.Background(), userID, hiddenID)
		if !errors.Is(err, ErrTopicNotFound) {
			t.Fatalf("expected ErrTopicNotFound, got %v", err)
		}
	})

	t.Run("allowed enroll succeeds with default AllowAllLevelAccess", func(t *testing.T) {
		svc := NewService(nil, repo, nil, nil, nil, nil)
		status, err := svc.EnrollTopic(context.Background(), userID, topicID)
		if err != nil {
			t.Fatalf("EnrollTopic() error = %v", err)
		}
		if !status.Enrolled || status.TotalCards != 5 {
			t.Fatalf("unexpected status: %+v", status)
		}
	})
}

func TestSRSServiceAntiFarmingAndIdempotency(t *testing.T) {
	userID := uuid.New()
	topicID := uuid.New()
	vocabID := uuid.New()
	now := time.Date(2026, 5, 10, 10, 0, 0, 0, time.UTC)

	repo := newMockSRSRepo()
	repo.cards[vocabID] = LockedCard{
		UserID:       userID,
		VocabularyID: vocabID,
		TopicID:      topicID,
		TopicActive:  true,
		TopicVisible: true,
		IntroducedAt: nil, // New card
		CardState:    CardState{State: StateNew, DueAt: now},
	}
	act := newStubActivity()
	svc := &service{
		repo:        repo,
		scheduler:   NewScheduler(),
		activity:    act,
		levelAccess: AllowAllLevelAccess{},
		clock:       func() time.Time { return now },
	}

	// 1. First review on new card with Again -> 2 XP (srs_new), requeue_in_session = true
	res1, err := svc.SubmitReview(context.Background(), userID, SubmitReviewRequest{
		VocabularyID:   vocabID,
		Rating:         RatingAgain,
		DurationMs:     1500,
		IdempotencyKey: "rev-1",
	})
	if err != nil {
		t.Fatalf("first review error = %v", err)
	}
	if res1.XPAwarded != 2 || res1.TodayXP != 2 || !res1.RequeueInSession {
		t.Fatalf("unexpected res1: %+v", res1)
	}

	// 2. Exact idempotent retry with same key -> 0 XP, no new log, returns recorded state
	retryRes, err := svc.SubmitReview(context.Background(), userID, SubmitReviewRequest{
		VocabularyID:   vocabID,
		Rating:         RatingAgain,
		DurationMs:     1500,
		IdempotencyKey: "rev-1",
	})
	if err != nil {
		t.Fatalf("idempotent retry error = %v", err)
	}
	if retryRes.XPAwarded != 0 || retryRes.TodayXP != 2 || retryRes.State != res1.State {
		t.Fatalf("unexpected idempotent retry: %+v", retryRes)
	}
	if len(repo.logs) != 1 {
		t.Fatalf("expected 1 review log after retry, got %d", len(repo.logs))
	}

	// 3. Re-review same card 1 minute later (different idempotency key) -> logs review, graduates card, but 0 extra XP (anti-farming)
	now = now.Add(time.Minute)
	res2, err := svc.SubmitReview(context.Background(), userID, SubmitReviewRequest{
		VocabularyID:   vocabID,
		Rating:         RatingGood,
		DurationMs:     1200,
		IdempotencyKey: "rev-2",
	})
	if err != nil {
		t.Fatalf("second review error = %v", err)
	}
	if res2.XPAwarded != 0 || res2.TodayXP != 2 || res2.RequeueInSession || res2.State != StateReview {
		t.Fatalf("expected 0 extra XP and graduation to Review, got %+v", res2)
	}
	if len(repo.logs) != 2 {
		t.Fatalf("expected 2 review logs, got %d", len(repo.logs))
	}

	// 4. Early review when card is NOT due today -> 0 XP and no activity.Record call
	callsBefore := len(act.calls)
	res3, err := svc.SubmitReview(context.Background(), userID, SubmitReviewRequest{
		VocabularyID:   vocabID,
		Rating:         RatingGood,
		DurationMs:     1000,
		IdempotencyKey: "rev-3",
	})
	if err != nil {
		t.Fatalf("early review error = %v", err)
	}
	if res3.XPAwarded != 0 || len(act.calls) != callsBefore {
		t.Fatalf("early review must not farm XP or record activity: res=%+v calls=%d/%d", res3, len(act.calls), callsBefore)
	}
}

func TestSRSServiceGetSessionResolvesAudioAndPreviews(t *testing.T) {
	userID := uuid.New()
	now := time.Date(2026, 5, 10, 10, 0, 0, 0, time.UTC)
	repo := newMockSRSRepo()
	repo.summary = Summary{DueCount: 0, NewAvailableCount: 1, DailyNewLimit: 10}
	repo.rows = []SessionCardRow{
		{
			VocabularyID: uuid.New(),
			TopicID:      uuid.New(),
			TopicTitle:   "Salam",
			Level:        "N5",
			CardState:    CardState{State: StateNew, DueAt: now},
			Kanji:        "水",
			Hiragana:     "みず",
			Furigana:     []Furigana{{Text: "水", Reading: "みず"}},
			Romaji:       "mizu",
			Translation:  "air",
			Example:      Example{Japanese: "水を飲みます。", Indonesian: "Minum air."},
			Type:         "noun",
			AudioBucket:  "kotoba-audio",
			AudioPath:    "mizu.mp3",
		},
	}

	svc := &service{
		repo:      repo,
		scheduler: NewScheduler(),
		storage:   stubStorage{base: "https://cdn.test"},
		clock:     func() time.Time { return now },
	}

	session, err := svc.GetSession(context.Background(), userID)
	if err != nil {
		t.Fatalf("GetSession() error = %v", err)
	}
	if session.SessionTotal != 1 || len(session.Cards) != 1 || !session.Cards[0].IsNew || session.DueRemaining != 0 || session.NewRemaining != 0 {
		t.Fatalf("unexpected single-batch session: %+v", session)
	}
	if session.Cards[0].AudioURL == nil || *session.Cards[0].AudioURL != "https://cdn.test/kotoba-audio/mizu.mp3" {
		t.Fatalf("unexpected audio_url: %v", session.Cards[0].AudioURL)
	}
	if session.Cards[0].PreviewIntervals.Good.Label != "10 mnt" {
		t.Fatalf("unexpected preview intervals: %+v", session.Cards[0].PreviewIntervals)
	}

	// Overflow case: 65 due cards total, 50 due + 2 new returned in current batch -> 15 due remaining, 0 new remaining.
	intro := now.Add(-24 * time.Hour)
	overflowRows := make([]SessionCardRow, 0, MaxSessionBatch+2)
	for i := 0; i < MaxSessionBatch; i++ {
		overflowRows = append(overflowRows, SessionCardRow{
			VocabularyID: uuid.New(),
			TopicID:      uuid.New(),
			TopicTitle:   "Due Topic",
			Level:        "N5",
			IntroducedAt: &intro,
			CardState:    CardState{State: StateReview, Stability: 2.0, Difficulty: 5.0, Reps: 1, DueAt: now.Add(-time.Hour), LastReviewAt: &intro},
			Kanji:        "日",
			Hiragana:     "ひ",
			Romaji:       "hi",
			Translation:  "hari",
		})
	}
	for i := 0; i < 2; i++ {
		overflowRows = append(overflowRows, SessionCardRow{
			VocabularyID: uuid.New(),
			TopicID:      uuid.New(),
			TopicTitle:   "New Topic",
			Level:        "N5",
			IntroducedAt: nil,
			CardState:    CardState{State: StateNew, DueAt: now},
			Kanji:        "月",
			Hiragana:     "つき",
			Romaji:       "tsuki",
			Translation:  "bulan",
		})
	}
	repo.summary = Summary{DueCount: 65, NewAvailableCount: 2, DailyNewLimit: 10}
	repo.rows = overflowRows

	overflowSession, err := svc.GetSession(context.Background(), userID)
	if err != nil {
		t.Fatalf("GetSession() overflow error = %v", err)
	}
	if overflowSession.SessionTotal != 52 || overflowSession.DueRemaining != 15 || overflowSession.NewRemaining != 0 {
		t.Fatalf("unexpected overflow session counts: total=%d due_remaining=%d new_remaining=%d", overflowSession.SessionTotal, overflowSession.DueRemaining, overflowSession.NewRemaining)
	}
}

func TestSRSServiceGetStatsCanonicalLevelsAndAccuracyRounding(t *testing.T) {
	userID := uuid.New()
	now := time.Date(2026, 5, 30, 12, 0, 0, 0, time.UTC)
	repo := newMockSRSRepo()
	repo.masteryRows = []LevelMastery{
		{LevelCode: "N3", TotalVocab: 40, EnrolledVocab: 10, LearningVocab: 4, MasteredVocab: 3},
		{LevelCode: "N5", TotalVocab: 100, EnrolledVocab: 50, LearningVocab: 20, MasteredVocab: 15},
	}
	repo.totalReviews = 3
	repo.correctReviews = 2

	svc := &service{
		repo:      repo,
		scheduler: NewScheduler(),
		clock:     func() time.Time { return now },
	}

	stats, err := svc.GetStats(context.Background(), userID)
	if err != nil {
		t.Fatalf("GetStats() error = %v", err)
	}
	if len(stats.MasteryByLevel) != 5 {
		t.Fatalf("expected 5 canonical levels, got %d", len(stats.MasteryByLevel))
	}
	wantCodes := []string{"N5", "N4", "N3", "N2", "N1"}
	for i, code := range wantCodes {
		if stats.MasteryByLevel[i].LevelCode != code {
			t.Fatalf("level[%d] = %s; want %s", i, stats.MasteryByLevel[i].LevelCode, code)
		}
	}
	if stats.MasteryByLevel[0].MasteredVocab != 15 || stats.MasteryByLevel[1].TotalVocab != 0 || stats.MasteryByLevel[2].LearningVocab != 4 {
		t.Fatalf("unexpected mastery values: %+v", stats.MasteryByLevel)
	}
	if stats.Accuracy30d.TotalReviews != 3 || stats.Accuracy30d.CorrectReviews != 2 || stats.Accuracy30d.AccuracyPercent != 66.7 {
		t.Fatalf("unexpected accuracy_30d: %+v", stats.Accuracy30d)
	}
	if !repo.accuracySince.Equal(now.Add(-30 * 24 * time.Hour)) {
		t.Fatalf("expected 30d cutoff %v, got %v", now.Add(-30*24*time.Hour), repo.accuracySince)
	}

	// Zero reviews -> accuracy_percent == 0
	repo.totalReviews = 0
	repo.correctReviews = 0
	zeroStats, err := svc.GetStats(context.Background(), userID)
	if err != nil {
		t.Fatalf("GetStats(zero) error = %v", err)
	}
	if zeroStats.Accuracy30d.AccuracyPercent != 0 {
		t.Fatalf("expected 0 accuracy when total_reviews=0, got %v", zeroStats.Accuracy30d.AccuracyPercent)
	}
}
