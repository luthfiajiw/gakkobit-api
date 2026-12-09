package reading

import (
	"context"
	"testing"
	"time"

	"nihon-no-hikari-api/internal/activity"
	"nihon-no-hikari-api/internal/testdb"
	"nihon-no-hikari-api/pkg/db"
	"nihon-no-hikari-api/pkg/jatokenizer"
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

func TestReadingMigration28AndDatabaseEndToEnd(t *testing.T) {
	pool := testdb.New(t, 31)
	ctx := context.Background()

	userID := uuid.New()
	coverID := uuid.New()
	topicID := uuid.New()
	vocabID := uuid.New()

	execSQL(t, pool, `INSERT INTO users(id, email, display_name, role) VALUES($1, 'dokkai@example.test', 'Dokkai User', 'Admin')`, userID)
	execSQL(t, pool, `INSERT INTO kotoba_media(id, kind, bucket, object_path, mime_type, size_bytes, uploaded_by, status)
		VALUES($1, 'cover', 'covers', 'dokkai.png', 'image/png', 100, $2, 'ready')`, coverID, userID)
	execSQL(t, pool, `INSERT INTO kotoba_topics(id, level_id, title, category, description, order_index, is_active, is_visible, cover_media_id)
		VALUES($1, (SELECT id FROM levels WHERE code='N5'), 'Dasar N5', 'Dasar', 'N5', 1, true, true, $2)`, topicID, coverID)
	execSQL(t, pool, `INSERT INTO kotoba_vocabularies(id, topic_id, kanji, hiragana, furigana, romaji, translation, example_japanese, example_indonesian, type, order_index)
		VALUES($1, $2, '勉強', 'べんきょう', '[{"text":"勉強","reading":"べんきょう"}]', 'benkyou', 'belajar', '勉強します。', 'Belajar.', 'noun', 1)`, vocabID, topicID)

	tok, err := jatokenizer.NewIPATokenizer()
	if err != nil {
		t.Fatal(err)
	}
	tx := db.NewTx(pool)
	now := time.Date(2026, 5, 10, 10, 0, 0, 0, time.UTC)
	svc := &service{
		tx:          tx,
		repo:        NewRepository(pool),
		tokenizer:   tok,
		levelAccess: AllowAllLevelAccess{},
		clock:       func() time.Time { return now },
	}

	// 1. Create published reading with Kagome auto-annotation + Kotoba gloss + question
	created, err := svc.Create(ctx, ReadingInput{
		Title:        "Belajar Bahasa Jepang",
		Level:        "N5",
		OrderIndex:   1,
		BodyRaw:      "日本語を勉強します。\n\n楽しいです。",
		Translations: []string{"Saya belajar bahasa Jepang.", "Menyenangkan."},
		Questions: []QuestionInput{
			{
				PromptText:   "Apa yang dipelajari?",
				Options:      []QuestionOption{{Label: "Bahasa Jepang"}, {Label: "Matematika"}},
				CorrectIndex: 0,
				Explanation:  "Teks menyebut 日本語.",
			},
		},
		IsPublished: true,
	})
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	if created.ParagraphCount != 2 || len(created.Questions) != 1 {
		t.Fatalf("unexpected created reading: %+v", created)
	}

	foundGloss := false
	for _, tk := range created.Annotation.Paragraphs[0].Sentences[0].Tokens {
		if tk.Surface == "勉強" && tk.GlossID == "belajar" && tk.VocabularyID != nil && *tk.VocabularyID == vocabID {
			foundGloss = true
		}
	}
	if !foundGloss {
		t.Fatalf("expected Kotoba gloss for 勉強 in %+v", created.Annotation.Paragraphs[0].Sentences[0].Tokens)
	}

	// 2. Complete via activity.CompletePractice(reading_complete) and verify completed_ever / completed_today
	actSvc := activity.NewService(tx, activity.NewRepository(pool))
	if _, err := actSvc.CompletePractice(ctx, userID, activity.PracticeCompleteRequest{
		Kind:   activity.KindReadingComplete,
		ItemID: created.ID,
	}); err != nil {
		t.Fatalf("CompletePractice(reading_complete) error = %v", err)
	}

	// Update clock to match real DB activity_events local_day (today in WIB)
	svc.clock = time.Now
	list, _, err := svc.ListStudent(ctx, userID, Filter{Level: "N5"})
	if err != nil || len(list) != 1 || !list[0].CompletedEver || !list[0].CompletedToday {
		t.Fatalf("expected completed_ever & completed_today true: list=%+v err=%v", list, err)
	}

	// Verify out-of-range pagination COUNT(*) fallback executes cleanly with matching $1/$2 parameters
	emptyPage, meta, err := svc.ListStudent(ctx, userID, Filter{
		Level:      "N5",
		Pagination: utils.PaginationParams{Page: 5, Limit: 10, Paginated: true},
	})
	if err != nil || len(emptyPage) != 0 || meta.Total != 1 {
		t.Fatalf("out-of-range page failed: len=%d meta=%+v err=%v", len(emptyPage), meta, err)
	}

	// 3. Migration 28 down/up roundtrip
	testdb.Migrate(t, pool, 28, "down")
	testdb.Migrate(t, pool, 28, "up")
}
