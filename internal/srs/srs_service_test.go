package srs

import (
	"context"
	"errors"
	"testing"
	"time"

	"nihon-no-hikari-api/internal/activity"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

type fakeRow struct {
	scanFn func(dest ...any) error
}

func (r fakeRow) Scan(dest ...any) error {
	return r.scanFn(dest...)
}

type fakeQuerier struct {
	queryRowFn func(ctx context.Context, sql string, args ...any) pgx.Row
}

func (f fakeQuerier) Exec(context.Context, string, ...any) (pgconn.CommandTag, error) {
	return pgconn.CommandTag{}, nil
}

func (f fakeQuerier) Query(context.Context, string, ...any) (pgx.Rows, error) {
	return nil, nil
}

func (f fakeQuerier) QueryRow(ctx context.Context, sql string, args ...any) pgx.Row {
	return f.queryRowFn(ctx, sql, args...)
}

type stubLevelAccess struct {
	allow bool
	err   error
}

func (s stubLevelAccess) CanAccessLevel(context.Context, uuid.UUID, uuid.UUID) (bool, error) {
	return s.allow, s.err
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

type cardKey struct {
	itemType ItemType
	itemID   uuid.UUID
}

type mockSRSRepo struct {
	cfg            UserSRSConfig
	topics         map[uuid.UUID]TopicInfo
	cards          map[cardKey]LockedCard
	logs           map[string]ReviewLog
	rows           []SessionCardRow
	summary        Summary
	status         TopicEnrollmentStatus
	kanjiSetStatus     EnrollmentStatus
	grammarTopicStatus EnrollmentStatus
	enrolledKanji      []uuid.UUID
	enrolledGrammar    []uuid.UUID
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
		cards:  make(map[cardKey]LockedCard),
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

func (m *mockSRSRepo) EnrollKanjiSet(_ context.Context, _, setID uuid.UUID, kanjiIDs []uuid.UUID) error {
	now := time.Now().UTC()
	m.enrolledKanji = kanjiIDs
	m.kanjiSetStatus = EnrollmentStatus{
		SourceType: SourceTypeKanjiSet,
		SourceID:   setID,
		Enrolled:   true,
		EnrolledAt: &now,
		TotalCards: len(kanjiIDs),
		NewCards:   len(kanjiIDs),
	}
	return nil
}

func (m *mockSRSRepo) GetKanjiSetStatus(_ context.Context, _, setID uuid.UUID, _ time.Time) (EnrollmentStatus, error) {
	if m.kanjiSetStatus.SourceID == uuid.Nil {
		return EnrollmentStatus{SourceType: SourceTypeKanjiSet, SourceID: setID}, nil
	}
	return m.kanjiSetStatus, nil
}

func (m *mockSRSRepo) EnrollGrammarTopic(_ context.Context, _, topicID uuid.UUID, pointIDs []uuid.UUID) error {
	now := time.Now().UTC()
	m.enrolledGrammar = pointIDs
	m.grammarTopicStatus = EnrollmentStatus{
		SourceType: SourceTypeGrammarTopic,
		SourceID:   topicID,
		Enrolled:   true,
		EnrolledAt: &now,
		TotalCards: len(pointIDs),
		NewCards:   len(pointIDs),
	}
	return nil
}

func (m *mockSRSRepo) GetGrammarTopicStatus(_ context.Context, _, topicID uuid.UUID, _ time.Time) (EnrollmentStatus, error) {
	if m.grammarTopicStatus.SourceID == uuid.Nil {
		return EnrollmentStatus{SourceType: SourceTypeGrammarTopic, SourceID: topicID}, nil
	}
	return m.grammarTopicStatus, nil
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
	if l.ItemID != nil {
		if card, exists := m.cards[cardKey{itemType: l.ItemType, itemID: *l.ItemID}]; exists {
			due := card.CardState.DueAt
			l.CurrentDueAt = &due
		}
	}
	return &l, nil
}

func (m *mockSRSRepo) LockCardForReview(_ context.Context, _ uuid.UUID, itemType ItemType, itemID uuid.UUID) (LockedCard, error) {
	c, ok := m.cards[cardKey{itemType: itemType, itemID: itemID}]
	if !ok {
		return LockedCard{}, ErrCardNotFound
	}
	return c, nil
}

func (m *mockSRSRepo) UpdateCardAndInsertLog(_ context.Context, _ uuid.UUID, itemType ItemType, itemID uuid.UUID, next CardState, introducedAt time.Time, log ReviewLog) error {
	k := cardKey{itemType: itemType, itemID: itemID}
	c := m.cards[k]
	c.CardState = next
	if c.IntroducedAt == nil {
		t := introducedAt
		c.IntroducedAt = &t
	}
	m.cards[k] = c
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
		svc := NewService(nil, repo, nil, nil, stubLevelAccess{allow: false})
		_, err := svc.EnrollTopic(context.Background(), userID, topicID)
		if !errors.Is(err, ErrLevelAccessRequired) {
			t.Fatalf("expected ErrLevelAccessRequired, got %v", err)
		}
	})

	t.Run("hidden topic returns ErrTopicNotFound", func(t *testing.T) {
		hiddenID := uuid.New()
		repo.topics[hiddenID] = TopicInfo{ID: hiddenID, LevelID: levelID, IsActive: true, IsVisible: false}
		svc := NewService(nil, repo, nil, nil, nil)
		_, err := svc.EnrollTopic(context.Background(), userID, hiddenID)
		if !errors.Is(err, ErrTopicNotFound) {
			t.Fatalf("expected ErrTopicNotFound, got %v", err)
		}
	})

	t.Run("allowed enroll succeeds with default AllowAllLevelAccess", func(t *testing.T) {
		svc := NewService(nil, repo, nil, nil, nil)
		status, err := svc.EnrollTopic(context.Background(), userID, topicID)
		if err != nil {
			t.Fatalf("EnrollTopic() error = %v", err)
		}
		if !status.Enrolled || status.TotalCards != 5 {
			t.Fatalf("unexpected status: %+v", status)
		}
	})

	t.Run("polymorphic Enroll supports kotoba_topic with LevelAccessChecker and rejects unimplemented/invalid types", func(t *testing.T) {
		deniedSvc := NewService(nil, repo, nil, nil, stubLevelAccess{allow: false})
		if _, err := deniedSvc.Enroll(context.Background(), userID, EnrollRequest{
			SourceType: SourceTypeKotobaTopic,
			SourceID:   topicID,
		}); !errors.Is(err, ErrLevelAccessRequired) {
			t.Fatalf("expected ErrLevelAccessRequired, got %v", err)
		}

		svc := NewService(nil, repo, nil, nil, nil)
		res, err := svc.Enroll(context.Background(), userID, EnrollRequest{
			SourceType: SourceTypeKotobaTopic,
			SourceID:   topicID,
		})
		if err != nil {
			t.Fatalf("Enroll(kotoba_topic) error = %v", err)
		}
		if res.SourceType != SourceTypeKotobaTopic || res.SourceID != topicID || !res.Enrolled || res.TotalCards != 5 {
			t.Fatalf("unexpected enrollment status: %+v", res)
		}

		for _, unimpl := range []SourceType{SourceTypeKanjiSet, SourceTypeGrammarTopic} {
			if _, err := svc.Enroll(context.Background(), userID, EnrollRequest{
				SourceType: unimpl,
				SourceID:   uuid.New(),
			}); !errors.Is(err, ErrSourceTypeNotSupported) {
				t.Fatalf("Enroll(%s) err = %v; want ErrSourceTypeNotSupported", unimpl, err)
			}
		}

		// With KanjiSetResolver wired, kanji_set enrolls and respects LevelAccessChecker
		kanjiSetID := uuid.New()
		kanjiIDs := []uuid.UUID{uuid.New(), uuid.New()}
		resolver := KanjiSetResolverFunc(func(_ context.Context, id uuid.UUID) (KanjiSetInfo, error) {
			if id != kanjiSetID {
				return KanjiSetInfo{}, ErrSourceNotFound
			}
			return KanjiSetInfo{SetID: kanjiSetID, LevelID: levelID, LevelCode: "N5", SetNumber: 1, KanjiIDs: kanjiIDs}, nil
		})
		kanjiSvcDenied := NewService(nil, repo, nil, nil, stubLevelAccess{allow: false}, resolver)
		if _, err := kanjiSvcDenied.Enroll(context.Background(), userID, EnrollRequest{
			SourceType: SourceTypeKanjiSet,
			SourceID:   kanjiSetID,
		}); !errors.Is(err, ErrLevelAccessRequired) {
			t.Fatalf("expected ErrLevelAccessRequired for kanji_set, got %v", err)
		}

		kanjiSvc := NewService(nil, repo, nil, nil, nil, resolver)
		kRes, err := kanjiSvc.Enroll(context.Background(), userID, EnrollRequest{
			SourceType: SourceTypeKanjiSet,
			SourceID:   kanjiSetID,
		})
		if err != nil {
			t.Fatalf("Enroll(kanji_set) error = %v", err)
		}
		if kRes.SourceType != SourceTypeKanjiSet || kRes.SourceID != kanjiSetID || !kRes.Enrolled || kRes.TotalCards != 2 {
			t.Fatalf("unexpected kanji_set enrollment status: %+v", kRes)
		}
		if _, err := kanjiSvc.Enroll(context.Background(), userID, EnrollRequest{
			SourceType: SourceTypeKanjiSet,
			SourceID:   uuid.New(),
		}); !errors.Is(err, ErrSourceNotFound) {
			t.Fatalf("expected ErrSourceNotFound for missing kanji_set, got %v", err)
		}

		// With GrammarTopicResolver wired, grammar_topic enrolls and respects LevelAccessChecker
		grammarTopicID := uuid.New()
		grammarPointIDs := []uuid.UUID{uuid.New(), uuid.New(), uuid.New()}
		grammarResolver := GrammarTopicResolverFunc(func(_ context.Context, id uuid.UUID) (GrammarTopicInfo, error) {
			if id != grammarTopicID {
				return GrammarTopicInfo{}, ErrSourceNotFound
			}
			return GrammarTopicInfo{TopicID: grammarTopicID, LevelID: levelID, LevelCode: "N5", PointIDs: grammarPointIDs}, nil
		})
		grammarSvcDenied := NewServiceWithResolvers(nil, repo, nil, nil, stubLevelAccess{allow: false}, resolver, grammarResolver)
		if _, err := grammarSvcDenied.Enroll(context.Background(), userID, EnrollRequest{
			SourceType: SourceTypeGrammarTopic,
			SourceID:   grammarTopicID,
		}); !errors.Is(err, ErrLevelAccessRequired) {
			t.Fatalf("expected ErrLevelAccessRequired for grammar_topic, got %v", err)
		}

		grammarSvc := NewServiceWithResolvers(nil, repo, nil, nil, nil, resolver, grammarResolver)
		gRes, err := grammarSvc.Enroll(context.Background(), userID, EnrollRequest{
			SourceType: SourceTypeGrammarTopic,
			SourceID:   grammarTopicID,
		})
		if err != nil {
			t.Fatalf("Enroll(grammar_topic) error = %v", err)
		}
		if gRes.SourceType != SourceTypeGrammarTopic || gRes.SourceID != grammarTopicID || !gRes.Enrolled || gRes.TotalCards != 3 {
			t.Fatalf("unexpected grammar_topic enrollment status: %+v", gRes)
		}
		if _, err := grammarSvc.Enroll(context.Background(), userID, EnrollRequest{
			SourceType: SourceTypeGrammarTopic,
			SourceID:   uuid.New(),
		}); !errors.Is(err, ErrSourceNotFound) {
			t.Fatalf("expected ErrSourceNotFound for missing grammar_topic, got %v", err)
		}

		if _, err := svc.Enroll(context.Background(), userID, EnrollRequest{
			SourceType: SourceType("unknown"),
			SourceID:   uuid.New(),
		}); !errors.Is(err, ErrInvalidEnrollmentInput) {
			t.Fatalf("Enroll(unknown) err = %v; want ErrInvalidEnrollmentInput", err)
		}

		if _, err := svc.Enroll(context.Background(), userID, EnrollRequest{
			SourceType: SourceTypeKotobaTopic,
			SourceID:   uuid.Nil,
		}); !errors.Is(err, ErrInvalidEnrollmentInput) {
			t.Fatalf("Enroll(nil source_id) err = %v; want ErrInvalidEnrollmentInput", err)
		}
	})
}

func TestSRSServiceAntiFarmingAndIdempotency(t *testing.T) {
	userID := uuid.New()
	topicID := uuid.New()
	vocabID := uuid.New()
	now := time.Date(2026, 5, 10, 10, 0, 0, 0, time.UTC)

	repo := newMockSRSRepo()
	repo.cards[cardKey{itemType: ItemTypeVocabulary, itemID: vocabID}] = LockedCard{
		UserID:        userID,
		ItemType:      ItemTypeVocabulary,
		ItemID:        vocabID,
		SourceType:    SourceTypeKotobaTopic,
		SourceID:      topicID,
		SourceActive:  true,
		SourceVisible: true,
		IntroducedAt:  nil, // New card
		CardState:     CardState{State: StateNew, DueAt: now},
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
	if res1.XPAwarded != 2 || res1.TodayXP != 2 || !res1.RequeueInSession || res1.ItemType != ItemTypeVocabulary || res1.ItemID != vocabID || res1.VocabularyID != vocabID {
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

func TestSRSServicePolymorphicReviewPayloads(t *testing.T) {
	userID := uuid.New()
	vocabID := uuid.New()
	kanjiID := uuid.New()
	topicID := uuid.New()
	setID := uuid.New()
	now := time.Date(2026, 5, 10, 10, 0, 0, 0, time.UTC)

	repo := newMockSRSRepo()
	repo.cards[cardKey{itemType: ItemTypeVocabulary, itemID: vocabID}] = LockedCard{
		UserID:        userID,
		ItemType:      ItemTypeVocabulary,
		ItemID:        vocabID,
		SourceType:    SourceTypeKotobaTopic,
		SourceID:      topicID,
		SourceActive:  true,
		SourceVisible: true,
		CardState:     CardState{State: StateNew, DueAt: now},
	}
	repo.cards[cardKey{itemType: ItemTypeKanji, itemID: kanjiID}] = LockedCard{
		UserID:        userID,
		ItemType:      ItemTypeKanji,
		ItemID:        kanjiID,
		SourceType:    SourceTypeKanjiSet,
		SourceID:      setID,
		SourceActive:  true,
		SourceVisible: true,
		CardState:     CardState{State: StateNew, DueAt: now},
	}
	act := newStubActivity()
	svc := &service{
		repo:        repo,
		scheduler:   NewScheduler(),
		activity:    act,
		levelAccess: AllowAllLevelAccess{},
		clock:       func() time.Time { return now },
	}

	// Polymorphic item_id without vocabulary_id works for vocabulary and populates VocabularyID for backward compat
	vRes, err := svc.SubmitReview(context.Background(), userID, SubmitReviewRequest{
		ItemType:       ItemTypeVocabulary,
		ItemID:         vocabID,
		Rating:         RatingGood,
		DurationMs:     900,
		IdempotencyKey: "poly-vocab-1",
	})
	if err != nil {
		t.Fatalf("polymorphic vocab review error = %v", err)
	}
	if vRes.ItemType != ItemTypeVocabulary || vRes.ItemID != vocabID || vRes.VocabularyID != vocabID || vRes.XPAwarded != 2 {
		t.Fatalf("unexpected vRes: %+v", vRes)
	}

	// Polymorphic kanji review uses namespaced XP key
	kRes, err := svc.SubmitReview(context.Background(), userID, SubmitReviewRequest{
		ItemType:       ItemTypeKanji,
		ItemID:         kanjiID,
		Rating:         RatingGood,
		DurationMs:     1100,
		IdempotencyKey: "poly-kanji-1",
	})
	if err != nil {
		t.Fatalf("polymorphic kanji review error = %v", err)
	}
	if kRes.ItemType != ItemTypeKanji || kRes.ItemID != kanjiID || kRes.VocabularyID != uuid.Nil || kRes.XPAwarded != 2 {
		t.Fatalf("unexpected kRes: %+v", kRes)
	}
	if len(act.calls) != 2 || act.calls[1].IdempotencyKey != "srs:kanji:"+kanjiID.String()+":2026-05-10" {
		t.Fatalf("unexpected activity calls: %+v", act.calls)
	}

	// Mismatched item_id and vocabulary_id is rejected
	if _, err := svc.SubmitReview(context.Background(), userID, SubmitReviewRequest{
		ItemType:       ItemTypeVocabulary,
		ItemID:         vocabID,
		VocabularyID:   kanjiID,
		Rating:         RatingGood,
		DurationMs:     1000,
		IdempotencyKey: "bad-mismatch",
	}); !errors.Is(err, ErrInvalidReviewInput) {
		t.Fatalf("expected ErrInvalidReviewInput on mismatch, got %v", err)
	}

	// Invalid item_type is rejected
	if _, err := svc.SubmitReview(context.Background(), userID, SubmitReviewRequest{
		ItemType:       ItemType("audio"),
		ItemID:         vocabID,
		Rating:         RatingGood,
		DurationMs:     1000,
		IdempotencyKey: "bad-type",
	}); !errors.Is(err, ErrInvalidReviewInput) {
		t.Fatalf("expected ErrInvalidReviewInput on invalid item_type, got %v", err)
	}
}

func TestSRSServiceGetSessionAndPreviews(t *testing.T) {
	userID := uuid.New()
	now := time.Date(2026, 5, 10, 10, 0, 0, 0, time.UTC)
	repo := newMockSRSRepo()
	repo.summary = Summary{DueCount: 0, NewAvailableCount: 1, DailyNewLimit: 10}
	vocabRowID := uuid.New()
	topicRowID := uuid.New()
	repo.rows = []SessionCardRow{
		{
			ItemType:    ItemTypeVocabulary,
			ItemID:      vocabRowID,
			SourceType:  SourceTypeKotobaTopic,
			SourceID:    topicRowID,
			TopicTitle:  "Salam",
			Level:       "N5",
			CardState:   CardState{State: StateNew, DueAt: now},
			Kanji:       "水",
			Hiragana:    "みず",
			Furigana:    []Furigana{{Text: "水", Reading: "みず"}},
			Romaji:      "mizu",
			Translation: "air",
			Example:     Example{Japanese: "水を飲みます。", Indonesian: "Minum air."},
			Type:        "noun",
		},
	}

	svc := &service{
		repo:      repo,
		scheduler: NewScheduler(),
		clock:     func() time.Time { return now },
	}

	session, err := svc.GetSession(context.Background(), userID)
	if err != nil {
		t.Fatalf("GetSession() error = %v", err)
	}
	if session.SessionTotal != 1 || len(session.Cards) != 1 || !session.Cards[0].IsNew || session.DueRemaining != 0 || session.NewRemaining != 0 {
		t.Fatalf("unexpected single-batch session: %+v", session)
	}
	if session.Cards[0].ItemType != ItemTypeVocabulary || session.Cards[0].ItemID != vocabRowID || session.Cards[0].VocabularyID != vocabRowID || session.Cards[0].SourceType != SourceTypeKotobaTopic || session.Cards[0].SourceID != topicRowID || session.Cards[0].TopicID != topicRowID {
		t.Fatalf("unexpected polymorphic/backward-compat fields on session card: %+v", session.Cards[0])
	}
	if session.Cards[0].PreviewIntervals.Good.Label != "10 mnt" {
		t.Fatalf("unexpected preview intervals: %+v", session.Cards[0].PreviewIntervals)
	}

	// Overflow case: 65 due cards total, 50 due + 2 new returned in current batch -> 15 due remaining, 0 new remaining.
	intro := now.Add(-24 * time.Hour)
	overflowRows := make([]SessionCardRow, 0, MaxSessionBatch+2)
	for i := 0; i < MaxSessionBatch; i++ {
		overflowRows = append(overflowRows, SessionCardRow{
			ItemType:     ItemTypeVocabulary,
			ItemID:       uuid.New(),
			SourceType:   SourceTypeKotobaTopic,
			SourceID:     uuid.New(),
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
			ItemType:     ItemTypeVocabulary,
			ItemID:       uuid.New(),
			SourceType:   SourceTypeKotobaTopic,
			SourceID:     uuid.New(),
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
	if len(stats.MasteryByLevel) != 2 {
		t.Fatalf("expected 2 active levels, got %d (%+v)", len(stats.MasteryByLevel), stats.MasteryByLevel)
	}
	wantCodes := []string{"N5", "N3"}
	for i, code := range wantCodes {
		if stats.MasteryByLevel[i].LevelCode != code {
			t.Fatalf("level[%d] = %s; want %s", i, stats.MasteryByLevel[i].LevelCode, code)
		}
	}
	if stats.MasteryByLevel[0].MasteredVocab != 15 || stats.MasteryByLevel[1].LearningVocab != 4 {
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

func TestBuildClozeSentence(t *testing.T) {
	start, end := 5, 9
	sentence := "ここで食べてもいいです。"
	if got := BuildClozeSentence(sentence, "", &start, &end); got != "ここで食べ（　　　）です。" {
		t.Fatalf("offset cloze = %q; want ここで食べ（　　　）です。", got)
	}
	if got := BuildClozeSentence(sentence, "てもいい", nil, nil); got != "ここで食べ（　　　）です。" {
		t.Fatalf("substring cloze = %q; want ここで食べ（　　　）です。", got)
	}
	if got := BuildClozeSentence(sentence, "", nil, nil); got != sentence {
		t.Fatalf("fallback cloze = %q; want %q", got, sentence)
	}
}

func TestActiveLevelAccess(t *testing.T) {
	ctx := context.Background()
	userID := uuid.New()
	levelID := uuid.New()

	t.Run("nil querier returns error", func(t *testing.T) {
		checker := NewActiveLevelAccess(nil)
		allowed, err := checker.CanAccessLevel(ctx, userID, levelID)
		if err == nil || allowed {
			t.Fatalf("expected error and false, got allowed=%v err=%v", allowed, err)
		}
	})

	t.Run("nil levelID returns false without querying", func(t *testing.T) {
		called := false
		checker := NewActiveLevelAccess(fakeQuerier{
			queryRowFn: func(context.Context, string, ...any) pgx.Row {
				called = true
				return fakeRow{scanFn: func(...any) error { return nil }}
			},
		})
		allowed, err := checker.CanAccessLevel(ctx, userID, uuid.Nil)
		if err != nil || allowed || called {
			t.Fatalf("expected false/nil/not-called, got allowed=%v err=%v called=%v", allowed, err, called)
		}
	})

	t.Run("missing level returns false, nil", func(t *testing.T) {
		checker := NewActiveLevelAccess(fakeQuerier{
			queryRowFn: func(context.Context, string, ...any) pgx.Row {
				return fakeRow{scanFn: func(...any) error { return pgx.ErrNoRows }}
			},
		})
		allowed, err := checker.CanAccessLevel(ctx, userID, levelID)
		if err != nil || allowed {
			t.Fatalf("expected false/nil, got allowed=%v err=%v", allowed, err)
		}
	})

	t.Run("inactive level returns false, nil", func(t *testing.T) {
		checker := NewActiveLevelAccess(fakeQuerier{
			queryRowFn: func(context.Context, string, ...any) pgx.Row {
				return fakeRow{scanFn: func(dest ...any) error {
					*(dest[0].(*bool)) = false
					return nil
				}}
			},
		})
		allowed, err := checker.CanAccessLevel(ctx, userID, levelID)
		if err != nil || allowed {
			t.Fatalf("expected false/nil, got allowed=%v err=%v", allowed, err)
		}
	})

	t.Run("active level returns true, nil", func(t *testing.T) {
		checker := NewActiveLevelAccess(fakeQuerier{
			queryRowFn: func(_ context.Context, sql string, args ...any) pgx.Row {
				if len(args) != 1 || args[0] != levelID {
					t.Fatalf("unexpected args: %v", args)
				}
				return fakeRow{scanFn: func(dest ...any) error {
					*(dest[0].(*bool)) = true
					return nil
				}}
			},
		})
		allowed, err := checker.CanAccessLevel(ctx, userID, levelID)
		if err != nil || !allowed {
			t.Fatalf("expected true/nil, got allowed=%v err=%v", allowed, err)
		}
	})

	t.Run("db error propagates", func(t *testing.T) {
		dbErr := errors.New("connection refused")
		checker := NewActiveLevelAccess(fakeQuerier{
			queryRowFn: func(context.Context, string, ...any) pgx.Row {
				return fakeRow{scanFn: func(...any) error { return dbErr }}
			},
		})
		allowed, err := checker.CanAccessLevel(ctx, userID, levelID)
		if !errors.Is(err, dbErr) || allowed {
			t.Fatalf("expected dbErr and false, got allowed=%v err=%v", allowed, err)
		}
	})
}

func TestSRSServiceLevelAccessOnStatusAndReview(t *testing.T) {
	userID := uuid.New()
	topicID := uuid.New()
	vocabID := uuid.New()
	levelID := uuid.New()
	now := time.Date(2026, 5, 10, 10, 0, 0, 0, time.UTC)

	repo := newMockSRSRepo()
	repo.topics[topicID] = TopicInfo{ID: topicID, LevelID: levelID, IsActive: true, IsVisible: true}
	repo.cards[cardKey{itemType: ItemTypeVocabulary, itemID: vocabID}] = LockedCard{
		UserID:        userID,
		ItemType:      ItemTypeVocabulary,
		ItemID:        vocabID,
		SourceType:    SourceTypeKotobaTopic,
		SourceID:      topicID,
		LevelID:       levelID,
		SourceActive:  true,
		SourceVisible: true,
		CardState:     CardState{State: StateNew, DueAt: now},
	}

	deniedSvc := NewService(nil, repo, nil, nil, stubLevelAccess{allow: false})
	if _, err := deniedSvc.GetTopicStatus(context.Background(), userID, topicID); !errors.Is(err, ErrLevelAccessRequired) {
		t.Fatalf("GetTopicStatus expected ErrLevelAccessRequired, got %v", err)
	}
	if _, err := deniedSvc.SubmitReview(context.Background(), userID, SubmitReviewRequest{
		ItemType:       ItemTypeVocabulary,
		ItemID:         vocabID,
		Rating:         RatingGood,
		DurationMs:     1000,
		IdempotencyKey: "denied-lvl-1",
	}); !errors.Is(err, ErrLevelAccessRequired) {
		t.Fatalf("SubmitReview expected ErrLevelAccessRequired, got %v", err)
	}
}
