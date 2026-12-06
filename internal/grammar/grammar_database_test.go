package grammar

import (
	"context"
	"errors"
	"strings"
	"testing"

	"nihon-no-hikari-api/internal/testdb"
	"nihon-no-hikari-api/pkg/db"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

func execSQL(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) {
	t.Helper()
	if _, err := pool.Exec(context.Background(), sql, args...); err != nil {
		t.Fatal(err)
	}
}

func TestGrammarMigration27AndDatabaseEndToEnd(t *testing.T) {
	pool := testdb.New(t, 27)
	ctx := context.Background()

	userID := uuid.New()
	execSQL(t, pool, `INSERT INTO users(id, email, display_name, role) VALUES($1, 'bunpou@example.test', 'Bunpou User', 'Admin')`, userID)

	svc := NewService(db.NewTx(pool), NewRepository(pool), AllowAllLevelAccess{})

	// 1. Create draft topic, verify hidden from students
	topic, err := svc.CreateTopic(ctx, TopicInput{
		Title:       "Izin & Larangan",
		Description: "Pola izin N5",
		Level:       "N5",
		OrderIndex:  1,
		IsPublished: false,
	})
	if err != nil {
		t.Fatalf("CreateTopic() error = %v", err)
	}
	if _, err := svc.GetStudentTopic(ctx, userID, topic.ID); !errors.Is(err, ErrTopicNotFound) {
		t.Fatalf("expected ErrTopicNotFound for draft topic, got %v", err)
	}

	// Publish topic with optimistic lock
	topic, err = svc.UpdateTopic(ctx, topic.ID, TopicInput{
		Title:       topic.Title,
		Description: topic.Description,
		Level:       "N5",
		OrderIndex:  1,
		IsPublished: true,
		Version:     topic.Version,
	})
	if err != nil || !topic.IsPublished || topic.Version != 2 {
		t.Fatalf("UpdateTopic publish failed: %+v err=%v", topic, err)
	}

	// 2. Create two published points (p2 links to p1) with sanitized HTML & examples
	start, end := 5, 9
	p1, err := svc.CreatePoint(ctx, PointInput{
		TopicID:         topic.ID,
		Pattern:         "〜てもいい",
		MeaningShort:    "Boleh melakukan ...",
		Formula:         []string{"KK bentuk て + もいい"},
		ExplanationHTML: `<p>Menyatakan izin</p><script>evil()</script>`,
		NotesHTML:       `<p>Formal: てもいいです</p>`,
		OrderIndex:      1,
		IsPublished:     true,
		Examples: []ExampleInput{
			{
				Japanese:       "ここで食べてもいいです。",
				Indonesian:     "Boleh makan di sini.",
				HighlightStart: &start,
				HighlightEnd:   &end,
				Tokens:         []string{"ここ", "で", "食べて", "も", "いい", "です"},
				Distractors:    []string{"は"},
			},
		},
	})
	if err != nil {
		t.Fatalf("CreatePoint(p1) error = %v", err)
	}
	if strings.Contains(p1.ExplanationHTML, "<script>") {
		t.Fatalf("HTML not sanitized: %q", p1.ExplanationHTML)
	}

	p2, err := svc.CreatePoint(ctx, PointInput{
		TopicID:         topic.ID,
		Pattern:         "〜てはいけない",
		MeaningShort:    "Tidak boleh melakukan ...",
		Formula:         []string{"KK bentuk て + はいけない"},
		RelatedPointIDs: []uuid.UUID{p1.ID},
		OrderIndex:      2,
		IsPublished:     true,
	})
	if err != nil {
		t.Fatalf("CreatePoint(p2) error = %v", err)
	}

	// Student detail resolves published related points
	studentP2, err := svc.GetStudentPoint(ctx, userID, p2.ID)
	if err != nil || len(studentP2.RelatedPoints) != 1 || studentP2.RelatedPoints[0].ID != p1.ID {
		t.Fatalf("unexpected studentP2 related points: %+v err=%v", studentP2, err)
	}

	// 3. Seed SRS enrollment & cards and verify delete triggers clean up zero orphans
	execSQL(t, pool, `INSERT INTO srs_enrollments(user_id, source_type, source_id) VALUES($1, 'grammar_topic', $2)`, userID, topic.ID)
	execSQL(t, pool, `INSERT INTO srs_cards(user_id, item_type, item_id, source_type, source_id)
		VALUES($1, 'grammar', $2, 'grammar_topic', $4), ($1, 'grammar', $3, 'grammar_topic', $4)`, userID, p1.ID, p2.ID, topic.ID)

	// Delete single point -> removes its srs_cards via trigger
	if err := svc.DeletePoint(ctx, p2.ID); err != nil {
		t.Fatalf("DeletePoint(p2) error = %v", err)
	}
	var p2Cards int
	_ = pool.QueryRow(ctx, `SELECT COUNT(*) FROM srs_cards WHERE user_id=$1 AND item_type='grammar' AND item_id=$2`, userID, p2.ID).Scan(&p2Cards)
	if p2Cards != 0 {
		t.Fatalf("expected 0 cards for deleted point p2, got %d", p2Cards)
	}

	// Delete topic -> removes remaining srs_cards and srs_enrollments via trigger
	if err := svc.DeleteTopic(ctx, topic.ID); err != nil {
		t.Fatalf("DeleteTopic() error = %v", err)
	}
	var remCards, remEnroll int
	_ = pool.QueryRow(ctx, `SELECT COUNT(*) FROM srs_cards WHERE user_id=$1 AND source_type='grammar_topic' AND source_id=$2`, userID, topic.ID).Scan(&remCards)
	_ = pool.QueryRow(ctx, `SELECT COUNT(*) FROM srs_enrollments WHERE user_id=$1 AND source_type='grammar_topic' AND source_id=$2`, userID, topic.ID).Scan(&remEnroll)
	if remCards != 0 || remEnroll != 0 {
		t.Fatalf("expected 0 remaining cards/enrollments after topic delete, got cards=%d enrollments=%d", remCards, remEnroll)
	}

	// 4. Migration 27 down/up roundtrip
	testdb.Migrate(t, pool, 27, "down")
	testdb.Migrate(t, pool, 27, "up")
}
