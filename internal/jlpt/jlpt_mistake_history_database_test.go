package jlpt

import (
	"context"
	"errors"
	"testing"
	"time"

	"nihon-no-hikari-api/internal/testdb"

	"github.com/google/uuid"
)

func TestMistakeReviewHistoryDatabase(t *testing.T) {
	pool := testdb.New(t, 41)
	ctx := context.Background()
	owner, other, first, last := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	if _, err := pool.Exec(ctx, `INSERT INTO users (id, email, display_name, role)
		VALUES ($1,'review-owner@example.test','Owner','User'), ($2,'review-other@example.test','Other','User')`, owner, other); err != nil {
		t.Fatal(err)
	}
	repo := &mistakesRepository{q: pool}
	session, err := repo.createReviewSession(ctx, owner, []uuid.UUID{first, last})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := repo.lockReviewSession(ctx, other, session, first); !errors.Is(err, ErrNotFound) {
		t.Fatalf("cross-account review session: %v", err)
	}
	if _, _, err := repo.lockReviewSession(ctx, owner, session, uuid.New()); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unexpected answer accepted: %v", err)
	}
	total, answers, err := repo.lockReviewSession(ctx, owner, session, first)
	if err != nil || total != 2 || len(answers) != 0 {
		t.Fatalf("new session: %d, %v, %v", total, answers, err)
	}
	answers[first.String()] = SubmitMistakeReviewData{MistakeID: first, IsCorrect: true, Graduated: true}
	now := time.Now()
	if err := repo.recordSessionAnswer(ctx, owner, session, total, answers, now); err != nil {
		t.Fatal(err)
	}
	var exists bool
	if err := pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM learning_activity_logs WHERE record_id = $1)`, session).Scan(&exists); err != nil || exists {
		t.Fatalf("unfinished session produced history: %v, %v", exists, err)
	}
	total, answers, err = repo.lockReviewSession(ctx, owner, session, last)
	if err != nil || !answers[first.String()].IsCorrect {
		t.Fatalf("saved first answer unavailable: %v, %v", answers, err)
	}
	answers[last.String()] = SubmitMistakeReviewData{MistakeID: last}
	if err := repo.recordSessionAnswer(ctx, owner, session, total, answers, now); err != nil {
		t.Fatal(err)
	}
	var correct, graduated int
	if err := pool.QueryRow(ctx, `SELECT (metadata->>'correct_count')::int, (metadata->>'graduated_count')::int
		FROM learning_activity_logs WHERE user_id = $1 AND record_id = $2`, owner, session).Scan(&correct, &graduated); err != nil || correct != 1 || graduated != 1 {
		t.Fatalf("unexpected completed result: %d, %d, %v", correct, graduated, err)
	}
}
