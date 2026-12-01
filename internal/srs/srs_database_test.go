package srs

import (
	"context"
	"errors"
	"testing"
	"time"

	"nihon-no-hikari-api/internal/activity"
	"nihon-no-hikari-api/internal/kotoba"
	"nihon-no-hikari-api/internal/testdb"
	"nihon-no-hikari-api/pkg/db"
	"nihon-no-hikari-api/pkg/supabasestorage"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

func execSQL(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) {
	t.Helper()
	if _, err := pool.Exec(context.Background(), sql, args...); err != nil {
		t.Fatal(err)
	}
}

func TestSRSDatabaseEndToEnd(t *testing.T) {
	pool := testdb.New(t, 21)
	ctx := context.Background()

	userID := uuid.New()
	coverID := uuid.New()
	topicID := uuid.New()
	word1 := uuid.New()
	word2 := uuid.New()

	execSQL(t, pool, `INSERT INTO users(id, email, display_name, role, daily_new_limit) VALUES($1, 'srs@example.test', 'SRS User', 'User', 5)`, userID)
	execSQL(t, pool, `INSERT INTO kotoba_media(id, kind, bucket, object_path, mime_type, size_bytes, uploaded_by, status)
		VALUES($1, 'cover', 'covers', 'srs.png', 'image/png', 100, $2, 'ready')`, coverID, userID)
	execSQL(t, pool, `INSERT INTO kotoba_topics(id, level_id, title, category, description, order_index, is_active, is_visible, cover_media_id)
		VALUES($1, (SELECT id FROM levels WHERE code='N5'), 'Dasar SRS', 'Dasar', 'Topik uji SRS', 1, true, true, $2)`, topicID, coverID)
	execSQL(t, pool, `INSERT INTO kotoba_vocabularies(id, topic_id, kanji, hiragana, furigana, romaji, translation, example_japanese, example_indonesian, type, order_index)
		VALUES
		($1, $3, '水', 'みず', '[{"text":"水","reading":"みず"}]', 'mizu', 'air', '水を飲みます。', 'Minum air.', 'noun', 1),
		($2, $3, '火', 'ひ', '[{"text":"火","reading":"ひ"}]', 'hi', 'api', '火が熱いです。', 'Api panas.', 'noun', 2)`,
		word1, word2, topicID)

	tx := db.NewTx(pool)
	actSvc := activity.NewService(tx, activity.NewRepository(pool))
	now := time.Date(2026, 5, 10, 10, 0, 0, 0, time.UTC)
	srsSvc := &service{
		tx:          tx,
		repo:        NewRepository(pool),
		scheduler:   NewScheduler(),
		activity:    actSvc,
		levelAccess: AllowAllLevelAccess{},
		clock:       func() time.Time { return now },
	}

	// 1. Enroll topic idempotently
	status1, err := srsSvc.EnrollTopic(ctx, userID, topicID)
	if err != nil {
		t.Fatalf("EnrollTopic() error = %v", err)
	}
	if !status1.Enrolled || status1.TotalCards != 2 || status1.NewCards != 2 {
		t.Fatalf("unexpected enroll status: %+v", status1)
	}
	status2, err := srsSvc.EnrollTopic(ctx, userID, topicID)
	if err != nil || status2.TotalCards != 2 {
		t.Fatalf("second EnrollTopic() failed: %+v err=%v", status2, err)
	}

	// 2. Session returns both new cards, leaving 0 remaining after this batch
	session, err := srsSvc.GetSession(ctx, userID)
	if err != nil || session.SessionTotal != 2 || session.DueRemaining != 0 || session.NewRemaining != 0 {
		t.Fatalf("unexpected session: %+v err=%v", session, err)
	}

	// 3. Review word1 with Again -> 2 XP, requeued; retry same idempotency key -> 0 XP; review again with Good -> 0 extra XP (anti-farming)
	rev1, err := srsSvc.SubmitReview(ctx, userID, SubmitReviewRequest{
		VocabularyID:   word1,
		Rating:         RatingAgain,
		DurationMs:     1500,
		IdempotencyKey: "db-rev-1",
	})
	if err != nil || rev1.XPAwarded != 2 || rev1.TodayXP != 2 || rev1.CurrentStreak != 1 || !rev1.RequeueInSession {
		t.Fatalf("unexpected rev1: %+v err=%v", rev1, err)
	}

	rev1Dup, err := srsSvc.SubmitReview(ctx, userID, SubmitReviewRequest{
		VocabularyID:   word1,
		Rating:         RatingAgain,
		DurationMs:     1500,
		IdempotencyKey: "db-rev-1",
	})
	if err != nil || rev1Dup.XPAwarded != 0 || rev1Dup.TodayXP != 2 {
		t.Fatalf("unexpected rev1Dup: %+v err=%v", rev1Dup, err)
	}

	now = now.Add(time.Minute)
	rev2, err := srsSvc.SubmitReview(ctx, userID, SubmitReviewRequest{
		VocabularyID:   word1,
		Rating:         RatingGood,
		DurationMs:     1200,
		IdempotencyKey: "db-rev-2",
	})
	if err != nil || rev2.XPAwarded != 0 || rev2.TodayXP != 2 || rev2.State != StateReview {
		t.Fatalf("unexpected rev2: %+v err=%v", rev2, err)
	}

	// 4. Editing a word via kotoba.Repository.Save preserves SRS card progress and review logs!
	kotobaRepo := kotoba.NewRepository(pool)
	kotobaSvc := kotoba.NewService(tx, kotobaRepo, supabasestorage.New("", "", nil), "covers", "audio")
	topicDetail, err := kotobaRepo.Get(ctx, topicID, true)
	if err != nil {
		t.Fatal(err)
	}
	editInput := kotoba.TopicInput{
		Title:        topicDetail.Title,
		Level:        topicDetail.Level,
		Category:     topicDetail.Category,
		Description:  topicDetail.Description,
		OrderIndex:   topicDetail.OrderIndex,
		IsActive:     *topicDetail.IsActive,
		IsVisible:    *topicDetail.IsVisible,
		CoverMediaID: *topicDetail.CoverMediaID,
		Version:      *topicDetail.Version,
	}
	for _, w := range topicDetail.Vocabulary {
		id := w.ID
		fields := w.WordFields
		if id == word1 {
			fields.Translation = "air minum"
		}
		editInput.Vocabulary = append(editInput.Vocabulary, kotoba.VocabularyInput{ID: &id, WordFields: fields, AudioMediaID: w.AudioMediaID})
	}
	if _, err := kotobaSvc.Save(ctx, topicID, editInput); err != nil {
		t.Fatalf("kotoba Save edit failed: %v", err)
	}
	afterEditStatus, err := srsSvc.GetTopicStatus(ctx, userID, topicID)
	if err != nil || afterEditStatus.TotalCards != 2 || afterEditStatus.ReviewCards != 1 {
		t.Fatalf("editing word must preserve SRS progress: %+v err=%v", afterEditStatus, err)
	}

	// 5. Hiding topic suspends cards without deleting them; unhiding restores them!
	execSQL(t, pool, `UPDATE kotoba_topics SET is_visible = false WHERE id = $1`, topicID)
	hiddenSummary, err := srsSvc.GetSummary(ctx, userID)
	if err != nil || hiddenSummary.TotalCards != 0 || hiddenSummary.NewAvailableCount != 0 {
		t.Fatalf("hidden topic cards should be suspended: %+v err=%v", hiddenSummary, err)
	}
	if _, err := srsSvc.SubmitReview(ctx, userID, SubmitReviewRequest{
		VocabularyID:   word2,
		Rating:         RatingGood,
		DurationMs:     1000,
		IdempotencyKey: "db-rev-suspended",
	}); !errors.Is(err, ErrCardSuspended) {
		t.Fatalf("expected ErrCardSuspended on hidden topic, got %v", err)
	}

	execSQL(t, pool, `UPDATE kotoba_topics SET is_visible = true WHERE id = $1`, topicID)
	restoredSummary, err := srsSvc.GetSummary(ctx, userID)
	if err != nil || restoredSummary.TotalCards != 2 || restoredSummary.NewAvailableCount != 1 {
		t.Fatalf("restored topic cards should reappear: %+v err=%v", restoredSummary, err)
	}

	// 6. Deleting word1 cascades srs_cards but sets srs_review_logs.vocabulary_id = NULL
	execSQL(t, pool, `DELETE FROM kotoba_vocabularies WHERE id = $1`, word1)
	var cardCount, nullLogCount int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM srs_cards WHERE user_id = $1 AND vocabulary_id = $2`, userID, word1).Scan(&cardCount); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM srs_review_logs WHERE user_id = $1 AND vocabulary_id IS NULL`, userID).Scan(&nullLogCount); err != nil {
		t.Fatal(err)
	}
	if cardCount != 0 || nullLogCount != 2 {
		t.Fatalf("cascade delete mismatch: cardCount=%d nullLogCount=%d; want 0 and 2", cardCount, nullLogCount)
	}

	// 7. Stats aggregates N5..N1 mastery (active+visible only, state=2 & stability>=21) and 30d accuracy
	execSQL(t, pool, `UPDATE srs_cards SET state = 2, stability = 25.0, introduced_at = $3 WHERE user_id = $1 AND vocabulary_id = $2`, userID, word2, now)
	// Insert an old review log > 30 days ago (must be excluded from accuracy_30d)
	execSQL(t, pool, `INSERT INTO srs_review_logs(id, user_id, vocabulary_id, rating, state_before, state_after, stability_after, difficulty_after, scheduled_days, duration_ms, reviewed_at, idempotency_key)
		VALUES($1, $2, $3, 1, 0, 1, 1.0, 5.0, 0, 500, $4, 'old-review-31d')`, uuid.New(), userID, word2, now.Add(-31*24*time.Hour))

	stats, err := srsSvc.GetStats(ctx, userID)
	if err != nil {
		t.Fatalf("GetStats() error = %v", err)
	}
	if len(stats.MasteryByLevel) != 5 || stats.MasteryByLevel[0].LevelCode != "N5" || stats.MasteryByLevel[4].LevelCode != "N1" {
		t.Fatalf("unexpected canonical mastery order: %+v", stats.MasteryByLevel)
	}
	if stats.MasteryByLevel[0].TotalVocab != 1 || stats.MasteryByLevel[0].EnrolledVocab != 1 || stats.MasteryByLevel[0].MasteredVocab != 1 || stats.MasteryByLevel[0].LearningVocab != 0 {
		t.Fatalf("unexpected N5 mastery counts: %+v", stats.MasteryByLevel[0])
	}
	// Earlier in test we submitted 2 reviews within 30d: rating=1 (Again) and rating=3 (Good) -> 1/2 = 50.0%
	if stats.Accuracy30d.TotalReviews != 2 || stats.Accuracy30d.CorrectReviews != 1 || stats.Accuracy30d.AccuracyPercent != 50.0 {
		t.Fatalf("unexpected 30d accuracy: %+v", stats.Accuracy30d)
	}

	// 8. Reset topic removes remaining cards and enrollment
	if err := srsSvc.ResetTopic(ctx, userID, topicID); err != nil {
		t.Fatalf("ResetTopic() error = %v", err)
	}
	resetStatus, err := srsSvc.GetTopicStatus(ctx, userID, topicID)
	if err != nil || resetStatus.Enrolled || resetStatus.TotalCards != 0 {
		t.Fatalf("unexpected status after reset: %+v err=%v", resetStatus, err)
	}
}
