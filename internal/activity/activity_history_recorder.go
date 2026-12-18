package activity

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"nihon-no-hikari-api/pkg/db"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// HistoryCompletion is populated by a feature after it verifies its own completion.
type HistoryCompletion struct {
	UserID, RecordID uuid.UUID
	Origin, Kind     string
	SourceID         *uuid.UUID
	Title, Level     string
	SearchText       string
	Metadata         any
	Receipt          any
	OccurredAt       time.Time
}

func RecordHistory(ctx context.Context, q db.Querier, c HistoryCompletion) (bool, error) {
	metadata, err := json.Marshal(c.Metadata)
	if err != nil {
		return false, err
	}
	var receipt *string
	if c.Receipt != nil {
		raw, err := json.Marshal(c.Receipt)
		if err != nil {
			return false, err
		}
		encoded := string(raw)
		receipt = &encoded
	}
	tag, err := q.Exec(ctx, `
		INSERT INTO learning_activity_logs
			(user_id, origin, record_id, kind, source_id, title, level, metadata, search_text, occurred_at, receipt)
		VALUES ($1, $2, $3, $4, $5, $6::text, nullif($7, ''), $8::jsonb, concat_ws(' ', $6::text, $9::text), $10, $11::jsonb)
		ON CONFLICT (user_id, origin, record_id) DO NOTHING`,
		c.UserID, c.Origin, c.RecordID, c.Kind, c.SourceID, c.Title, c.Level, string(metadata), c.SearchText, c.OccurredAt, receipt)
	return tag.RowsAffected() != 0, err
}

func (r *dbRepository) recordPracticeHistory(ctx context.Context, userID uuid.UUID, req PracticeCompleteRequest, now time.Time) (bool, error) {
	var title, level, terms, kind string
	err := r.q.QueryRow(ctx, `
		SELECT k.character, l.code, array_to_string(k.meanings_id, ' '), 'kanji_practiced'
		FROM kanji k JOIN levels l ON l.id = k.level_id
		WHERE $1 = 'kanji_practice' AND k.id = $2 AND k.is_published AND l.is_active
		UNION ALL
		SELECT g.pattern, l.code, g.meaning_short, 'grammar_practiced'
		FROM grammar_points g JOIN grammar_topics t ON t.id = g.topic_id JOIN levels l ON l.id = g.level_id
		WHERE $1 = 'grammar_practice' AND g.id = $2 AND g.is_published AND t.is_published AND l.is_active
		UNION ALL
		SELECT r.title, l.code, '', 'reading_completed'
		FROM readings r JOIN levels l ON l.id = r.level_id
		WHERE $1 = 'reading_complete' AND r.id = $2 AND r.is_published AND l.is_active
		    AND NOT EXISTS (SELECT 1 FROM reading_questions q WHERE q.reading_id = r.id)
	`, req.Kind, req.ItemID).Scan(&title, &level, &terms, &kind)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, ErrInvalidPracticeInput
	}
	if err != nil {
		return false, err
	}
	metadata := map[string]any{}
	if req.ExerciseType != "" {
		metadata["exercise_type"] = req.ExerciseType
	}
	if req.AttemptCount != nil {
		metadata["attempt_count"] = *req.AttemptCount
	}
	return RecordHistory(ctx, r.q, HistoryCompletion{
		UserID: userID, Origin: "practice:" + req.Kind, RecordID: *req.CompletionID,
		Kind: kind, SourceID: &req.ItemID, Title: title, Level: level, SearchText: terms, Metadata: metadata, OccurredAt: now,
	})
}
