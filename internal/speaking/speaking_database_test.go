package speaking

import (
	"context"
	"errors"
	"testing"
	"time"

	"nihon-no-hikari-api/internal/activity"
	"nihon-no-hikari-api/internal/speech"
	"nihon-no-hikari-api/internal/testdb"
	"nihon-no-hikari-api/pkg/db"
	"nihon-no-hikari-api/pkg/utils"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

func execSQL(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) {
	t.Helper()
	if _, err := pool.Exec(context.Background(), sql, args...); err != nil {
		t.Fatal(err)
	}
}

func TestSpeakingMigration30AndLearningProgressEndToEnd(t *testing.T) {
	pool := testdb.New(t, 31)
	ctx := context.Background()

	userID := uuid.New()
	execSQL(t, pool, `INSERT INTO users(id, email, display_name, role, timezone) VALUES ($1, 'speaking-student@example.test', 'Student', 'User', 'Asia/Jakarta')`, userID)

	var n5ID uuid.UUID
	if err := pool.QueryRow(ctx, `SELECT id FROM levels WHERE code = 'N5'`).Scan(&n5ID); err != nil {
		t.Fatal(err)
	}

	// Seed published content across Kotoba, Kanji, Bunpou, Dokkai, and Choukai
	coverID := uuid.New()
	topicID := uuid.New()
	vocabID := uuid.New()
	execSQL(t, pool, `INSERT INTO kotoba_media(id, kind, bucket, object_path, mime_type, size_bytes, uploaded_by, status) VALUES ($1, 'cover', 'kotoba-covers', 'covers/c1.png', 'image/png', 100, $2, 'ready')`, coverID, userID)
	execSQL(t, pool, `INSERT INTO kotoba_topics(id, level_id, title, category, description, order_index, is_active, is_visible, cover_media_id) VALUES ($1, $2, 'Salam N5', 'Dasar', 'Desc', 1, true, true, $3)`, topicID, n5ID, coverID)
	execSQL(t, pool, `INSERT INTO kotoba_vocabularies(id, topic_id, kanji, hiragana, furigana, romaji, translation, example_japanese, example_indonesian, type, order_index) VALUES ($1, $2, '水', 'みず', '[{"text":"水","reading":"みず"}]'::jsonb, 'mizu', 'air', '水を飲みます。', 'Minum air.', 'Kata Benda', 1)`, vocabID, topicID)

	kanjiID := uuid.New()
	execSQL(t, pool, `INSERT INTO kanji(id, character, level_id, order_index, meanings_id, stroke_count, stroke_data, is_published) VALUES ($1, '水', $2, 1, ARRAY['air'], 4, '[]'::jsonb, true)`, kanjiID, n5ID)

	gTopicID := uuid.New()
	gPointID := uuid.New()
	gExID := uuid.New()
	execSQL(t, pool, `INSERT INTO grammar_topics(id, title, level_id, order_index, is_published) VALUES ($1, 'Bab 1', $2, 1, true)`, gTopicID, n5ID)
	execSQL(t, pool, `INSERT INTO grammar_points(id, topic_id, level_id, pattern, meaning_short, order_index, is_published) VALUES ($1, $2, $3, '〜てもいい', 'boleh', 1, true)`, gPointID, gTopicID, n5ID)
	execSQL(t, pool, `INSERT INTO grammar_examples(id, grammar_point_id, japanese, furigana, indonesian, order_index) VALUES ($1, $2, '食べてもいいです。', '[]'::jsonb, 'Boleh makan.', 1)`, gExID, gPointID)

	readingID := uuid.New()
	execSQL(t, pool, `INSERT INTO readings(id, title, level_id, order_index, body_raw, annotation, translations, is_published) VALUES ($1, 'Bacaan 1', $2, 1, 'こんにちは。', '{"paragraphs":[{"index":0,"sentences":[{"text":"こんにちは。","tokens":[{"surface":"こんにちは","reading":"こんにちは"}]}]}]}'::jsonb, '["Halo."]'::jsonb, true)`, readingID, n5ID)

	lSetID := uuid.New()
	lItemID := uuid.New()
	lAttemptID := uuid.New()
	execSQL(t, pool, `INSERT INTO listening_sets(id, title, level_id, item_type, order_index, is_published) VALUES ($1, 'Choukai 1', $2, 'kadai', 1, true)`, lSetID, n5ID)
	execSQL(t, pool, `INSERT INTO listening_items(id, set_id, item_type, order_index, prompt_text, script, options, correct_index) VALUES ($1, $2, 'kadai', 1, 'Soal 1', '[{"speaker":"A","voice":"ja-JP-NanamiNeural","text":"元気ですか。","furigana":[],"pause_ms":0}]'::jsonb, '[{"index":0,"label":"A"},{"index":1,"label":"B"}]'::jsonb, 0)`, lItemID, lSetID)
	execSQL(t, pool, `INSERT INTO listening_attempts(id, user_id, set_id, mode, total_items, correct_count, score_percent, submitted_at) VALUES ($1, $2, $3, 'practice', 1, 1, 100, now())`, lAttemptID, userID, lSetID)

	// Enroll SRS cards (vocabulary mastered, kanji enrolled, grammar mastered) and reading_complete event
	execSQL(t, pool, `INSERT INTO srs_cards(user_id, item_type, item_id, source_type, source_id, state, stability, introduced_at) VALUES
		($1, 'vocabulary', $2, 'kotoba_topic', $3, 2, 30.0, now()),
		($1, 'kanji', $4, 'kanji_set', $5, 1, 5.0, now()),
		($1, 'grammar', $6, 'grammar_topic', $7, 2, 25.0, now())`,
		userID, vocabID, topicID, kanjiID, uuid.New(), gPointID, gTopicID)

	tx := db.NewTx(pool)
	now := time.Now().UTC()
	actSvc := activity.NewServiceWithSpeakingQuota(tx, activity.NewRepository(pool), 2)
	if _, err := actSvc.CompletePractice(ctx, userID, activity.PracticeCompleteRequest{
		Kind:   activity.KindReadingComplete,
		ItemID: readingID,
	}); err != nil {
		t.Fatal(err)
	}

	toks := &mockTokenExchanger{data: speech.TokenData{Token: "tok", Region: "southeastasia", ExpiresAt: now.Add(9 * time.Minute)}}
	svc := &service{
		tx:             tx,
		repo:           NewRepository(pool),
		activity:       actSvc,
		tokens:         toks,
		levelAccess:    AllowAllLevelAccess{},
		storage:        mockMediaURLBuilder{enabled: true},
		dailyLimit:     2,
		maxDurationSec: 15,
		clock:          func() time.Time { return now },
	}

	// 1. Record 3 speaking results on the same item -> enforces atomic quota cap (3), keeps best score, handles real(float32) identical retry (80.1), awards XP once
	actSvc = activity.NewServiceWithSpeakingQuota(tx, activity.NewRepository(pool), 3)
	svc.activity = actSvc
	svc.dailyLimit = 3
	itemKey := "word:" + vocabID.String()
	r1, err := svc.RecordResult(ctx, userID, RecordResultRequest{
		SourceType: SourceTypeKotoba, ItemKey: itemKey, Level: "N5", ReferenceText: "水",
		DurationMs: 1200, OverallScore: 80.1, AccuracyScore: 82, FluencyScore: 78, CompletenessScore: 85,
	})
	if err != nil || !r1.IsNewBest || r1.XPAwarded != 2 || r1.Quota.UsedToday != 1 {
		t.Fatalf("r1 failed: %+v err=%v", r1, err)
	}
	rRetry, err := svc.RecordResult(ctx, userID, RecordResultRequest{
		SourceType: SourceTypeKotoba, ItemKey: itemKey, Level: "N5", ReferenceText: "水",
		DurationMs: 1150, OverallScore: 80.1, AccuracyScore: 70, FluencyScore: 70, CompletenessScore: 70,
	})
	if err != nil || rRetry.IsNewBest || rRetry.BestOverallScore != 80.1 || rRetry.BestAccuracyScore != 82 || rRetry.AttemptsCount != 2 || rRetry.Quota.UsedToday != 2 {
		t.Fatalf("identical float32 retry must not flip is_new_best: %+v err=%v", rRetry, err)
	}
	r2, err := svc.RecordResult(ctx, userID, RecordResultRequest{
		SourceType: SourceTypeKotoba, ItemKey: itemKey, Level: "N5", ReferenceText: "水",
		DurationMs: 1100, OverallScore: 90, AccuracyScore: 92, FluencyScore: 88, CompletenessScore: 94,
	})
	if err != nil || !r2.IsNewBest || r2.BestOverallScore != 90 || r2.AttemptsCount != 3 || r2.XPAwarded != 0 || r2.Quota.UsedToday != 3 {
		t.Fatalf("r2 failed: %+v err=%v", r2, err)
	}
	if _, err := svc.RecordResult(ctx, userID, RecordResultRequest{
		SourceType: SourceTypeKotoba, ItemKey: itemKey, Level: "N5", ReferenceText: "水",
		DurationMs: 1000, OverallScore: 95,
	}); !errors.Is(err, ErrQuotaExceeded) {
		t.Fatalf("expected ErrQuotaExceeded on 4th attempt, got %v", err)
	}

	// 2. Shadowing deck aggregates all 4 sources (2 kotoba + 1 grammar + 1 reading + 1 listening = 5) and joins best score
	deck, meta, err := svc.ListShadowingDeck(ctx, userID, ShadowingFilter{
		Level:      "N5",
		Source:     "all",
		Pagination: utils.PaginationParams{Page: 1, Limit: 20, Paginated: true},
	})
	if err != nil || meta.Total != 5 || len(deck) != 5 {
		t.Fatalf("unexpected shadowing deck: len=%d meta=%+v err=%v", len(deck), meta, err)
	}
	if deck[0].ItemKey != itemKey || deck[0].BestOverallScore == nil || *deck[0].BestOverallScore != 90 || deck[0].AttemptsCount != 3 {
		t.Fatalf("expected best score joined on deck[0]: %+v", deck[0])
	}

	// 3. GET /api/v1/activity/learning-progress aggregates all 6 modules accurately
	prog, err := actSvc.GetLearningProgress(ctx, userID)
	if err != nil {
		t.Fatalf("GetLearningProgress error: %v", err)
	}
	if prog.Kotoba.EnrolledCards != 1 || prog.Kotoba.MasteredCards != 1 ||
		prog.Kanji.EnrolledCards != 1 || prog.Kanji.MasteredCards != 0 || prog.Kanji.TotalPublished != 1 ||
		prog.Grammar.EnrolledCards != 1 || prog.Grammar.MasteredCards != 1 || prog.Grammar.TotalPublished != 1 ||
		prog.Reading.CompletedCount != 1 || prog.Reading.TotalPublished != 1 ||
		prog.Listening.CompletedSets != 1 || prog.Listening.TotalPublishedSets != 1 ||
		prog.Speaking.PracticedItems != 1 || prog.Speaking.AverageBestScore != 90 || prog.Speaking.DailyQuotaUsed != 3 || prog.Speaking.DailyQuotaLimit != 3 {
		t.Fatalf("unexpected learning progress: %+v", prog)
	}

	// 4. Migration 30 down/up roundtrip
	testdb.Migrate(t, pool, 30, "down")
	testdb.Migrate(t, pool, 30, "up")
}
