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
	pool := testdb.New(t, 31)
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
	// Activity.GetToday reads the current logical day, including for duplicate reviews.
	_, dayStart, _ := activity.LocalDay(time.Now(), activity.DefaultTimezone)
	now := dayStart.Add(12 * time.Hour)
	srsSvc := &service{
		tx:          tx,
		repo:        NewRepository(pool),
		scheduler:   NewScheduler(),
		activity:    actSvc,
		levelAccess: AllowAllLevelAccess{},
		clock:       func() time.Time { return now },
	}

	// 1. Enroll topic idempotently via generic Enroll and legacy EnrollTopic
	enrollRes, err := srsSvc.Enroll(ctx, userID, EnrollRequest{
		SourceType: SourceTypeKotobaTopic,
		SourceID:   topicID,
	})
	if err != nil {
		t.Fatalf("Enroll() error = %v", err)
	}
	if !enrollRes.Enrolled || enrollRes.SourceType != SourceTypeKotobaTopic || enrollRes.SourceID != topicID || enrollRes.TotalCards != 2 || enrollRes.NewCards != 2 {
		t.Fatalf("unexpected generic enroll status: %+v", enrollRes)
	}
	status2, err := srsSvc.EnrollTopic(ctx, userID, topicID)
	if err != nil || status2.TotalCards != 2 {
		t.Fatalf("second EnrollTopic() failed: %+v err=%v", status2, err)
	}

	// 2. Session returns both new cards with polymorphic + legacy fields, leaving 0 remaining after this batch
	session, err := srsSvc.GetSession(ctx, userID)
	if err != nil || session.SessionTotal != 2 || session.DueRemaining != 0 || session.NewRemaining != 0 {
		t.Fatalf("unexpected session: %+v err=%v", session, err)
	}
	if session.Cards[0].ItemType != ItemTypeVocabulary || session.Cards[0].ItemID != session.Cards[0].VocabularyID || session.Cards[0].SourceType != SourceTypeKotobaTopic || session.Cards[0].SourceID != topicID {
		t.Fatalf("unexpected session card polymorphic fields: %+v", session.Cards[0])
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
	kotobaSvc := kotoba.NewService(tx, kotobaRepo, supabasestorage.New("", "", nil), "covers")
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
		editInput.Vocabulary = append(editInput.Vocabulary, kotoba.VocabularyInput{ID: &id, WordFields: fields})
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

	// 6. Deleting word1 triggers cleanup of srs_cards while preserving historical srs_review_logs
	execSQL(t, pool, `DELETE FROM kotoba_vocabularies WHERE id = $1`, word1)
	var cardCount, preservedLogCount int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM srs_cards WHERE user_id = $1 AND item_type = 'vocabulary' AND item_id = $2`, userID, word1).Scan(&cardCount); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM srs_review_logs WHERE user_id = $1 AND item_type = 'vocabulary' AND item_id = $2`, userID, word1).Scan(&preservedLogCount); err != nil {
		t.Fatal(err)
	}
	if cardCount != 0 || preservedLogCount != 2 {
		t.Fatalf("delete cleanup mismatch: cardCount=%d preservedLogCount=%d; want 0 and 2", cardCount, preservedLogCount)
	}

	// 7. Stats aggregates N5..N1 mastery (active+visible only, state=2 & stability>=21) and 30d accuracy
	execSQL(t, pool, `UPDATE srs_cards SET state = 2, stability = 25.0, introduced_at = $3 WHERE user_id = $1 AND item_type = 'vocabulary' AND item_id = $2`, userID, word2, now)
	// Insert an old review log > 30 days ago (must be excluded from accuracy_30d)
	execSQL(t, pool, `INSERT INTO srs_review_logs(id, user_id, item_type, item_id, rating, state_before, state_after, stability_after, difficulty_after, scheduled_days, duration_ms, reviewed_at, idempotency_key)
		VALUES($1, $2, 'vocabulary', $3, 1, 0, 1, 1.0, 5.0, 0, 500, $4, 'old-review-31d')`, uuid.New(), userID, word2, now.Add(-31*24*time.Hour))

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

	// 9. Deleting a kotoba_topic cleans up both srs_cards and srs_enrollments via trigger
	if _, err := srsSvc.EnrollTopic(ctx, userID, topicID); err != nil {
		t.Fatalf("re-enroll before topic delete failed: %v", err)
	}
	execSQL(t, pool, `DELETE FROM kotoba_topics WHERE id = $1`, topicID)
	var remainingCards, remainingEnrollments int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM srs_cards WHERE user_id = $1 AND source_type = 'kotoba_topic' AND source_id = $2`, userID, topicID).Scan(&remainingCards); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM srs_enrollments WHERE user_id = $1 AND source_type = 'kotoba_topic' AND source_id = $2`, userID, topicID).Scan(&remainingEnrollments); err != nil {
		t.Fatal(err)
	}
	if remainingCards != 0 || remainingEnrollments != 0 {
		t.Fatalf("topic delete cleanup mismatch: cards=%d enrollments=%d; want 0 and 0", remainingCards, remainingEnrollments)
	}
}

func TestSRSMigration25BackfillCleanupAndRoundtrip(t *testing.T) {
	pool := testdb.New(t, 24)
	ctx := context.Background()

	userID := uuid.New()
	coverID := uuid.New()
	topicID := uuid.New()
	word1 := uuid.New()
	word2 := uuid.New()

	execSQL(t, pool, `INSERT INTO users(id, email, display_name, role) VALUES($1, 'mig25@example.test', 'Mig 25', 'User')`, userID)
	execSQL(t, pool, `INSERT INTO kotoba_media(id, kind, bucket, object_path, mime_type, size_bytes, uploaded_by, status)
		VALUES($1, 'cover', 'covers', 'mig25.png', 'image/png', 100, $2, 'ready')`, coverID, userID)
	execSQL(t, pool, `INSERT INTO kotoba_topics(id, level_id, title, category, description, order_index, is_active, is_visible, cover_media_id)
		VALUES($1, (SELECT id FROM levels WHERE code='N5'), 'Mig Topic', 'Dasar', 'Backfill test', 1, true, true, $2)`, topicID, coverID)
	execSQL(t, pool, `INSERT INTO kotoba_vocabularies(id, topic_id, kanji, hiragana, furigana, romaji, translation, example_japanese, example_indonesian, type, order_index)
		VALUES
		($1, $3, '山', 'やま', '[]', 'yama', 'gunung', '山。', 'Gunung.', 'noun', 1),
		($2, $3, '川', 'かわ', '[]', 'kawa', 'sungai', '川。', 'Sungai.', 'noun', 2)`,
		word1, word2, topicID)

	// Seed pre-migration-25 SRS rows (including a historical log whose vocabulary_id is already NULL)
	execSQL(t, pool, `INSERT INTO srs_topic_enrollments(user_id, topic_id) VALUES($1, $2)`, userID, topicID)
	execSQL(t, pool, `INSERT INTO srs_cards(user_id, vocabulary_id, topic_id, state, stability, difficulty)
		VALUES ($1, $2, $4, 2, 10.0, 5.0), ($1, $3, $4, 0, 0, 0)`, userID, word1, word2, topicID)
	execSQL(t, pool, `INSERT INTO srs_review_logs(id, user_id, vocabulary_id, rating, state_before, state_after, stability_after, difficulty_after, scheduled_days, duration_ms, idempotency_key)
		VALUES
		($1, $2, $3, 3, 0, 2, 10.0, 5.0, 10, 1000, 'pre25-live'),
		($4, $2, NULL, 1, 1, 1, 1.0, 6.0, 0, 800, 'pre25-null')`,
		uuid.New(), userID, word1, uuid.New())

	// Migrate UP to 25
	testdb.Migrate(t, pool, 25, "up")

	// Verify backfill of srs_cards, srs_enrollments, srs_review_logs
	var backfilledCards, backfilledEnrollments, backfilledLiveLogs, backfilledNullLogs int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM srs_cards WHERE user_id=$1 AND item_type='vocabulary' AND source_type='kotoba_topic' AND source_id=$2`, userID, topicID).Scan(&backfilledCards); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM srs_enrollments WHERE user_id=$1 AND source_type='kotoba_topic' AND source_id=$2`, userID, topicID).Scan(&backfilledEnrollments); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM srs_review_logs WHERE user_id=$1 AND item_type='vocabulary' AND item_id=$2`, userID, word1).Scan(&backfilledLiveLogs); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM srs_review_logs WHERE user_id=$1 AND item_type='vocabulary' AND item_id IS NULL`, userID).Scan(&backfilledNullLogs); err != nil {
		t.Fatal(err)
	}
	if backfilledCards != 2 || backfilledEnrollments != 1 || backfilledLiveLogs != 1 || backfilledNullLogs != 1 {
		t.Fatalf("backfill mismatch: cards=%d enrollments=%d liveLogs=%d nullLogs=%d", backfilledCards, backfilledEnrollments, backfilledLiveLogs, backfilledNullLogs)
	}

	// Delete word1 -> card removed by trigger, log preserved
	execSQL(t, pool, `DELETE FROM kotoba_vocabularies WHERE id = $1`, word1)
	var afterWordDelCards, afterWordDelLogs int
	_ = pool.QueryRow(ctx, `SELECT COUNT(*) FROM srs_cards WHERE user_id=$1`, userID).Scan(&afterWordDelCards)
	_ = pool.QueryRow(ctx, `SELECT COUNT(*) FROM srs_review_logs WHERE user_id=$1`, userID).Scan(&afterWordDelLogs)
	if afterWordDelCards != 1 || afterWordDelLogs != 2 {
		t.Fatalf("after vocab delete: cards=%d logs=%d; want 1 and 2", afterWordDelCards, afterWordDelLogs)
	}

	// Migrate DOWN from 25 -> must succeed even with deleted-word review log!
	testdb.Migrate(t, pool, 25, "down")
	var restoredCards, restoredEnrollments, restoredNullLogs int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM srs_cards WHERE user_id=$1 AND vocabulary_id=$2 AND topic_id=$3`, userID, word2, topicID).Scan(&restoredCards); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM srs_topic_enrollments WHERE user_id=$1 AND topic_id=$2`, userID, topicID).Scan(&restoredEnrollments); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM srs_review_logs WHERE user_id=$1 AND vocabulary_id IS NULL`, userID).Scan(&restoredNullLogs); err != nil {
		t.Fatal(err)
	}
	if restoredCards != 1 || restoredEnrollments != 1 || restoredNullLogs != 2 {
		t.Fatalf("down migration mismatch: cards=%d enrollments=%d nullLogs=%d", restoredCards, restoredEnrollments, restoredNullLogs)
	}

	// Migrate UP again cleanly
	testdb.Migrate(t, pool, 25, "up")
}

func TestSRSKanjiSetUnifiedSessionAndReview(t *testing.T) {
	pool := testdb.New(t, 31)
	ctx := context.Background()

	userID := uuid.New()
	kanjiID := uuid.New()
	setID := uuid.New()
	var n5LevelID uuid.UUID

	execSQL(t, pool, `INSERT INTO users(id, email, display_name, role, daily_new_limit) VALUES($1, 'srs-kanji@example.test', 'SRS Kanji', 'User', 5)`, userID)
	if err := pool.QueryRow(ctx, `SELECT id FROM levels WHERE code = 'N5'`).Scan(&n5LevelID); err != nil {
		t.Fatal(err)
	}
	execSQL(t, pool, `INSERT INTO kanji(id, character, level_id, order_index, meanings_id, onyomi, kunyomi, stroke_count, radical_id, is_published)
		VALUES($1, '水', $2, 1, ARRAY['air'], ARRAY['スイ'], ARRAY['みず'], 4, 85, true)`, kanjiID, n5LevelID)
	execSQL(t, pool, `INSERT INTO kanji_examples(kanji_id, word, reading, furigana, meaning_id, order_index)
		VALUES($1, '水曜日', 'すいようび', '[{"text":"水曜日","reading":"すいようび"}]'::jsonb, 'hari Rabu', 1)`, kanjiID)

	tx := db.NewTx(pool)
	actSvc := activity.NewService(tx, activity.NewRepository(pool))
	now := time.Date(2026, 5, 10, 10, 0, 0, 0, time.UTC)
	resolver := KanjiSetResolverFunc(func(_ context.Context, id uuid.UUID) (KanjiSetInfo, error) {
		if id != setID {
			return KanjiSetInfo{}, ErrSourceNotFound
		}
		return KanjiSetInfo{SetID: setID, LevelID: n5LevelID, LevelCode: "N5", SetNumber: 1, KanjiIDs: []uuid.UUID{kanjiID}}, nil
	})
	srsSvc := &service{
		tx:          tx,
		repo:        NewRepository(pool),
		scheduler:   NewScheduler(),
		activity:    actSvc,
		levelAccess: AllowAllLevelAccess{},
		kanjiSets:   resolver,
		clock:       func() time.Time { return now },
	}

	// Enroll kanji_set
	status, err := srsSvc.Enroll(ctx, userID, EnrollRequest{SourceType: SourceTypeKanjiSet, SourceID: setID})
	if err != nil || !status.Enrolled || status.TotalCards != 1 || status.NewCards != 1 {
		t.Fatalf("Enroll(kanji_set) failed: status=%+v err=%v", status, err)
	}

	// Session returns kanji_card with radical & examples
	session, err := srsSvc.GetSession(ctx, userID)
	if err != nil || session.SessionTotal != 1 || session.Cards[0].ItemType != ItemTypeKanji || session.Cards[0].KanjiCard == nil {
		t.Fatalf("unexpected kanji session: %+v err=%v", session, err)
	}
	if session.Cards[0].KanjiCard.Character != "水" || len(session.Cards[0].KanjiCard.Examples) != 1 || session.Cards[0].KanjiCard.Radical == nil || session.Cards[0].KanjiCard.Radical.ID != 85 {
		t.Fatalf("unexpected kanji_card payload: %+v", session.Cards[0].KanjiCard)
	}

	// Submit polymorphic review for kanji
	rev, err := srsSvc.SubmitReview(ctx, userID, SubmitReviewRequest{
		ItemType:       ItemTypeKanji,
		ItemID:         kanjiID,
		Rating:         RatingGood,
		DurationMs:     1200,
		IdempotencyKey: "kanji-rev-1",
	})
	if err != nil || rev.ItemType != ItemTypeKanji || rev.ItemID != kanjiID || rev.XPAwarded != 2 || rev.CurrentStreak != 1 {
		t.Fatalf("SubmitReview(kanji) failed: rev=%+v err=%v", rev, err)
	}

	// Unpublishing kanji suspends its SRS card
	execSQL(t, pool, `UPDATE kanji SET is_published = false WHERE id = $1`, kanjiID)
	if _, err := srsSvc.SubmitReview(ctx, userID, SubmitReviewRequest{
		ItemType:       ItemTypeKanji,
		ItemID:         kanjiID,
		Rating:         RatingGood,
		DurationMs:     1000,
		IdempotencyKey: "kanji-rev-suspended",
	}); !errors.Is(err, ErrCardSuspended) {
		t.Fatalf("expected ErrCardSuspended on unpublished kanji, got %v", err)
	}
}

func TestSRSGrammarTopicUnifiedSessionAndReview(t *testing.T) {
	pool := testdb.New(t, 31)
	ctx := context.Background()

	userID := uuid.New()
	topicID := uuid.New()
	pointID := uuid.New()
	var n5LevelID uuid.UUID

	execSQL(t, pool, `INSERT INTO users(id, email, display_name, role, daily_new_limit) VALUES($1, 'srs-grammar@example.test', 'SRS Grammar', 'User', 5)`, userID)
	if err := pool.QueryRow(ctx, `SELECT id FROM levels WHERE code = 'N5'`).Scan(&n5LevelID); err != nil {
		t.Fatal(err)
	}
	execSQL(t, pool, `INSERT INTO grammar_topics(id, title, description, level_id, order_index, is_published)
		VALUES($1, 'Izin', 'Pola izin', $2, 1, true)`, topicID, n5LevelID)
	execSQL(t, pool, `INSERT INTO grammar_points(id, topic_id, level_id, pattern, meaning_short, formula, order_index, is_published)
		VALUES($1, $2, $3, '〜てもいい', 'Boleh melakukan', '["KK bentuk て + もいい"]'::jsonb, 1, true)`, pointID, topicID, n5LevelID)
	execSQL(t, pool, `INSERT INTO grammar_examples(grammar_point_id, japanese, furigana, indonesian, highlight_text, highlight_start, highlight_end, order_index)
		VALUES($1, 'ここで食べてもいいです。', '[{"text":"ここで食べてもいいです。"}]'::jsonb, 'Boleh makan di sini.', 'てもいい', 5, 9, 1)`, pointID)

	tx := db.NewTx(pool)
	actSvc := activity.NewService(tx, activity.NewRepository(pool))
	now := time.Date(2026, 5, 10, 10, 0, 0, 0, time.UTC)
	grammarResolver := GrammarTopicResolverFunc(func(_ context.Context, id uuid.UUID) (GrammarTopicInfo, error) {
		if id != topicID {
			return GrammarTopicInfo{}, ErrSourceNotFound
		}
		return GrammarTopicInfo{TopicID: topicID, LevelID: n5LevelID, LevelCode: "N5", PointIDs: []uuid.UUID{pointID}}, nil
	})
	srsSvc := &service{
		tx:            tx,
		repo:          NewRepository(pool),
		scheduler:     NewScheduler(),
		activity:      actSvc,
		levelAccess:   AllowAllLevelAccess{},
		grammarTopics: grammarResolver,
		clock:         func() time.Time { return now },
	}

	status, err := srsSvc.Enroll(ctx, userID, EnrollRequest{SourceType: SourceTypeGrammarTopic, SourceID: topicID})
	if err != nil || !status.Enrolled || status.TotalCards != 1 || status.NewCards != 1 {
		t.Fatalf("Enroll(grammar_topic) failed: status=%+v err=%v", status, err)
	}

	session, err := srsSvc.GetSession(ctx, userID)
	if err != nil || session.SessionTotal != 1 || session.Cards[0].ItemType != ItemTypeGrammar || session.Cards[0].GrammarCard == nil {
		t.Fatalf("unexpected grammar session: %+v err=%v", session, err)
	}
	if session.Cards[0].GrammarCard.Pattern != "〜てもいい" || session.Cards[0].GrammarCard.ClozeSentence != "ここで食べ（　　　）です。" {
		t.Fatalf("unexpected grammar_card payload: %+v", session.Cards[0].GrammarCard)
	}

	rev, err := srsSvc.SubmitReview(ctx, userID, SubmitReviewRequest{
		ItemType:       ItemTypeGrammar,
		ItemID:         pointID,
		Rating:         RatingGood,
		DurationMs:     1300,
		IdempotencyKey: "grammar-rev-1",
	})
	if err != nil || rev.ItemType != ItemTypeGrammar || rev.ItemID != pointID || rev.XPAwarded != 2 || rev.CurrentStreak != 1 {
		t.Fatalf("SubmitReview(grammar) failed: rev=%+v err=%v", rev, err)
	}

	// Unpublishing parent topic suspends grammar card cleanly
	execSQL(t, pool, `UPDATE grammar_topics SET is_published = false WHERE id = $1`, topicID)
	if _, err := srsSvc.SubmitReview(ctx, userID, SubmitReviewRequest{
		ItemType:       ItemTypeGrammar,
		ItemID:         pointID,
		Rating:         RatingGood,
		DurationMs:     1000,
		IdempotencyKey: "grammar-rev-suspended",
	}); !errors.Is(err, ErrCardSuspended) {
		t.Fatalf("expected ErrCardSuspended on unpublished grammar topic, got %v", err)
	}
}
