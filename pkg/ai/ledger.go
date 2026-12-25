package ai

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Entry struct {
	User                                     uuid.UUID
	Feature, Operation, Model, PromptVersion string
	Reserved                                 int64
	Requested                                int
}

type Ledger interface {
	Reserve(context.Context, Entry, int, int, int64) (int64, error)
	Finish(context.Context, int64, Usage, int64, int, int, int64, string, string) error
}

type PostgresLedger struct{ Pool *pgxpool.Pool }

func (l PostgresLedger) Reserve(ctx context.Context, e Entry, perMinute, perDay int, budget int64) (int64, error) {
	tx, err := l.Pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer func() {
		rbCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		_ = tx.Rollback(rbCtx)
	}()
	// Serialize reservations across API instances; no lock is held during inference.
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(42799421)`); err != nil {
		return 0, err
	}
	var now time.Time
	if err := tx.QueryRow(ctx, `SELECT clock_timestamp()`).Scan(&now); err != nil {
		return 0, err
	}
	var minute, day int
	if err := tx.QueryRow(ctx, `
		SELECT count(*) FILTER (WHERE created_at >= $2::timestamptz - interval '1 minute'),
		       count(*) FILTER (WHERE created_at >= date_trunc('day', $2::timestamptz, 'UTC'))
		FROM ai_generation_logs WHERE user_id = $1
		AND created_at >= LEAST(date_trunc('day', $2::timestamptz, 'UTC'), $2::timestamptz - interval '1 minute')`, e.User, now).Scan(&minute, &day); err != nil {
		return 0, err
	}
	if minute >= perMinute || day >= perDay {
		return 0, ErrRateLimit
	}
	var spent int64
	if err := tx.QueryRow(ctx, `SELECT COALESCE(sum(cost_microusd), 0) FROM ai_generation_logs
		WHERE created_at >= date_trunc('month', $1::timestamptz, 'UTC')`, now).Scan(&spent); err != nil {
		return 0, err
	}
	if spent+e.Reserved > budget {
		return 0, ErrRateLimit
	}
	var id int64
	if err := tx.QueryRow(ctx, `INSERT INTO ai_generation_logs
		(user_id, feature, operation, model, prompt_version, cost_microusd, requested_count, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8) RETURNING id`,
		e.User, e.Feature, e.Operation, e.Model, e.PromptVersion, e.Reserved, e.Requested, now).Scan(&id); err != nil {
		return 0, err
	}
	return id, tx.Commit(ctx)
}

func (l PostgresLedger) Finish(ctx context.Context, id int64, usage Usage, cost int64, generated, valid int, duration int64, status, code string) error {
	_, err := l.Pool.Exec(ctx, `UPDATE ai_generation_logs SET input_tokens = $2, output_tokens = $3,
		cost_microusd = $4, generated_count = $5, valid_count = $6, duration_ms = $7,
		status = $8, error_code = NULLIF($9, '') WHERE id = $1`, id, usage.InputTokens, usage.OutputTokens,
		cost, generated, valid, duration, status, code)
	return err
}
