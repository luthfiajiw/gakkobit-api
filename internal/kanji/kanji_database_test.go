package kanji

import (
	"context"
	"errors"
	"testing"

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

func TestKanjiMigration26AndDatabaseEndToEnd(t *testing.T) {
	pool := testdb.New(t, 31)
	ctx := context.Background()

	// 1. Verify all 214 Kangxi radicals were seeded by migration 26
	var radicalCount int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM public.kanji_radicals`).Scan(&radicalCount); err != nil {
		t.Fatal(err)
	}
	if radicalCount != 214 {
		t.Fatalf("expected 214 Kangxi radicals, got %d", radicalCount)
	}

	userID := uuid.New()
	coverID := uuid.New()
	topicN5 := uuid.New()
	topicN4 := uuid.New()
	topicHidden := uuid.New()
	kanjiID := uuid.New()
	var n5LevelID uuid.UUID

	execSQL(t, pool, `INSERT INTO users(id, email, display_name, role) VALUES($1, 'kanji@example.test', 'Kanji User', 'Admin')`, userID)
	if err := pool.QueryRow(ctx, `SELECT id FROM levels WHERE code = 'N5'`).Scan(&n5LevelID); err != nil {
		t.Fatal(err)
	}
	execSQL(t, pool, `INSERT INTO kotoba_media(id, kind, bucket, object_path, mime_type, size_bytes, uploaded_by, status)
		VALUES($1, 'cover', 'covers', 'kanji.png', 'image/png', 100, $2, 'ready')`, coverID, userID)
	execSQL(t, pool, `INSERT INTO kotoba_topics(id, level_id, title, category, description, order_index, is_active, is_visible, cover_media_id)
		VALUES
		($1, (SELECT id FROM levels WHERE code='N5'), 'Dasar N5', 'Dasar', 'N5', 1, true, true, $4),
		($2, (SELECT id FROM levels WHERE code='N4'), 'Lanjut N4', 'Dasar', 'N4', 1, true, true, $4),
		($3, (SELECT id FROM levels WHERE code='N5'), 'Hidden N5', 'Dasar', 'Hidden', 2, true, false, $4)`,
		topicN5, topicN4, topicHidden, coverID)
	execSQL(t, pool, `INSERT INTO kotoba_vocabularies(id, topic_id, kanji, hiragana, furigana, romaji, translation, example_japanese, example_indonesian, type, order_index)
		VALUES
		($1, $4, '水', 'みず', '[{"text":"水","reading":"みず"}]', 'mizu', 'air', '水。', 'Air.', 'noun', 1),
		($2, $5, '水泳', 'すいえい', '[{"text":"水泳","reading":"すいえい"}]', 'suiei', 'berenang', '水泳。', 'Berenang.', 'noun', 1),
		($3, $6, '水道', 'すいどう', '[{"text":"水道","reading":"すいどう"}]', 'suidou', 'keran', '水道。', 'Keran.', 'noun', 1)`,
		uuid.New(), uuid.New(), uuid.New(), topicN5, topicN4, topicHidden)

	// Insert draft kanji 水
	execSQL(t, pool, `INSERT INTO kanji(id, character, level_id, order_index, meanings_en, onyomi, kunyomi, stroke_count, radical_id, frequency, source_version, is_published)
		VALUES($1, '水', $2, 1, ARRAY['water'], ARRAY['スイ'], ARRAY['みず'], 4, 85, 223, 'seed-v1', false)`, kanjiID, n5LevelID)

	svc := NewService(db.NewTx(pool), NewRepository(pool), AllowAllLevelAccess{})

	// 2. Draft kanji is hidden from student list/detail but visible in admin list/detail
	studentItems, _, err := svc.ListStudent(ctx, Filter{Level: "N5", Pagination: utils.PaginationParams{}})
	if err != nil || len(studentItems) != 0 {
		t.Fatalf("draft must not appear in student list: len=%d err=%v", len(studentItems), err)
	}
	if _, err := svc.GetStudentDetail(ctx, userID, kanjiID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound for draft student detail, got %v", err)
	}

	adminItems, _, err := svc.ListAdmin(ctx, Filter{Status: "draft"})
	if err != nil || len(adminItems) != 1 || adminItems[0].Character != "水" {
		t.Fatalf("expected 1 draft in admin list, got %+v err=%v", adminItems, err)
	}

	// 3. Update radical name_id and publish kanji with optimistic lock + manual examples
	rad, err := svc.UpdateRadical(ctx, 85, UpdateRadicalInput{NameID: "air"})
	if err != nil || rad.NameID != "air" {
		t.Fatalf("UpdateRadical failed: %+v err=%v", rad, err)
	}
	updated, err := svc.UpdateAdmin(ctx, kanjiID, UpdateKanjiInput{
		Level:       "N5",
		OrderIndex:  1,
		MeaningsID:  []string{"air"},
		Onyomi:      []string{"スイ"},
		Kunyomi:     []string{"みず"},
		RadicalID:   &rad.ID,
		IsPublished: true,
		Version:     1,
		ManualExamples: []ManualExampleInput{
			{Word: "水曜日", Reading: "すいようび", MeaningID: "hari Rabu"},
		},
	})
	if err != nil || !updated.IsPublished || updated.Version != 2 || len(updated.ManualExamples) != 1 {
		t.Fatalf("UpdateAdmin publish failed: %+v err=%v", updated, err)
	}

	// Stale version returns ErrConflict
	if _, err := svc.UpdateAdmin(ctx, kanjiID, UpdateKanjiInput{
		Level:       "N5",
		MeaningsID:  []string{"air"},
		IsPublished: true,
		Version:     1,
	}); !errors.Is(err, ErrConflict) {
		t.Fatalf("expected ErrConflict on stale version, got %v", err)
	}

	// 4. Student detail returns kotoba_examples prioritizing N5 over N4 and excluding hidden topic
	detail, err := svc.GetStudentDetail(ctx, userID, kanjiID)
	if err != nil {
		t.Fatalf("GetStudentDetail failed: %v", err)
	}
	if len(detail.KotobaExamples) != 2 || detail.KotobaExamples[0].Level != "N5" || detail.KotobaExamples[1].Level != "N4" {
		t.Fatalf("unexpected kotoba_examples priority/filtering: %+v", detail.KotobaExamples)
	}
	if len(detail.ManualExamples) != 1 || detail.Radical == nil || detail.Radical.NameID != "air" {
		t.Fatalf("unexpected manual examples or radical: %+v", detail)
	}

	// 5. Automatic set generation + kanji delete trigger cleans up srs_cards
	sets, err := svc.ListSets(ctx, userID, "N5")
	if err != nil || len(sets) != 1 || sets[0].KanjiCount != 1 {
		t.Fatalf("unexpected sets: %+v err=%v", sets, err)
	}
	execSQL(t, pool, `INSERT INTO srs_cards(user_id, item_type, item_id, source_type, source_id)
		VALUES($1, 'kanji', $2, 'kanji_set', $3)`, userID, kanjiID, sets[0].SetID)
	execSQL(t, pool, `DELETE FROM kanji WHERE id = $1`, kanjiID)

	var remainingCards int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM srs_cards WHERE user_id = $1 AND item_type = 'kanji' AND item_id = $2`, userID, kanjiID).Scan(&remainingCards); err != nil {
		t.Fatal(err)
	}
	if remainingCards != 0 {
		t.Fatalf("expected kanji delete trigger to remove srs_cards, got %d", remainingCards)
	}

	// 6. Migration 26 down/up roundtrip
	testdb.Migrate(t, pool, 26, "down")
	testdb.Migrate(t, pool, 26, "up")
}
