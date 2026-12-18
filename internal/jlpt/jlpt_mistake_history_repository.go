package jlpt

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"nihon-no-hikari-api/internal/activity"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

type mistakeHistoryRepository interface {
	createReviewSession(context.Context, uuid.UUID, []uuid.UUID) (uuid.UUID, error)
	lockReviewSession(context.Context, uuid.UUID, uuid.UUID, uuid.UUID) (int, map[string]SubmitMistakeReviewData, error)
	recordSessionAnswer(context.Context, uuid.UUID, uuid.UUID, int, map[string]SubmitMistakeReviewData, time.Time) error
}

func (r *mistakesRepository) createReviewSession(ctx context.Context, userID uuid.UUID, itemIDs []uuid.UUID) (uuid.UUID, error) {
	id := uuid.New()
	items := make([]string, 0, len(itemIDs))
	for _, itemID := range itemIDs {
		items = append(items, itemID.String())
	}
	// Old sessions and their transient answer receipts are not part of the permanent history.
	_, err := r.q.Exec(ctx, `
		WITH expired AS (
			DELETE FROM mistake_review_sessions WHERE user_id = $1 AND created_at < now() - interval '7 days'
		)
		INSERT INTO mistake_review_sessions (user_id, id, item_ids) VALUES ($1, $2, $3::uuid[])
	`, userID, id, items)
	return id, err
}

func (r *mistakesRepository) lockReviewSession(ctx context.Context, userID, sessionID, mistakeID uuid.UUID) (int, map[string]SubmitMistakeReviewData, error) {
	var itemIDs []uuid.UUID
	var answers map[string]SubmitMistakeReviewData
	err := r.q.QueryRow(ctx, `
		SELECT item_ids, answers FROM mistake_review_sessions WHERE user_id = $1 AND id = $2 FOR UPDATE
	`, userID, sessionID).Scan(&itemIDs, &answers)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && !slices.Contains(itemIDs, mistakeID)) {
		return 0, nil, ErrNotFound
	}
	return len(itemIDs), answers, err
}

func (r *mistakesRepository) recordSessionAnswer(ctx context.Context, userID, sessionID uuid.UUID, total int, answers map[string]SubmitMistakeReviewData, at time.Time) error {
	payload, err := json.Marshal(answers)
	if err != nil {
		return err
	}
	if _, err := r.q.Exec(ctx, `
		UPDATE mistake_review_sessions SET answers = $3::jsonb WHERE user_id = $1 AND id = $2
	`, userID, sessionID, string(payload)); err != nil {
		return err
	}
	if len(answers) != total {
		return nil
	}
	correct, graduated := 0, 0
	for _, answer := range answers {
		if answer.IsCorrect {
			correct++
		}
		if answer.Graduated {
			graduated++
		}
	}
	_, err = activity.RecordHistory(ctx, r.q, activity.HistoryCompletion{
		UserID: userID, RecordID: sessionID, Origin: "mistake_review_session", Kind: "mistake_review_completed",
		Title: "Review Bank Soal Salah", OccurredAt: at,
		Metadata: map[string]any{"total_items": total, "correct_count": correct, "graduated_count": graduated},
	})
	return err
}
