package ai

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"runtime/debug"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Job struct {
	ID           uuid.UUID       `json:"id"`
	Feature      string          `json:"feature"`
	Status       string          `json:"status"`
	CreatedAt    time.Time       `json:"created_at"`
	FinishedAt   *time.Time      `json:"finished_at,omitempty"`
	ErrorCode    *string         `json:"error_code,omitempty"`
	ErrorMessage *string         `json:"error_message,omitempty"`
	Request      json.RawMessage `json:"request,omitempty"`
	Result       json.RawMessage `json:"result,omitempty"`
	Topic        string          `json:"topic,omitempty"`
	Level        string          `json:"level,omitempty"`
	TargetID     string          `json:"target_id,omitempty"`
	Usage        string          `json:"usage,omitempty"`
	Section      string          `json:"section,omitempty"`
	Mondai       string          `json:"mondai_type,omitempty"`
}

const jobColumns = `id, feature, status, created_at, finished_at, error_code, error_message,
	COALESCE(NULLIF(request->>'topic', ''), request->>'pattern', ''),
	COALESCE(request->>'level', ''), CASE WHEN feature = 'kanji' THEN COALESCE(request->>'id', '') ELSE '' END,
	COALESCE(request->>'usage', ''), COALESCE(request->>'section', ''), COALESCE(request->>'mondai_type', '')`

func (j *Job) fields() []any {
	return []any{&j.ID, &j.Feature, &j.Status, &j.CreatedAt, &j.FinishedAt, &j.ErrorCode, &j.ErrorMessage,
		&j.Topic, &j.Level, &j.TargetID, &j.Usage, &j.Section, &j.Mondai}
}

type JobQueue struct {
	pool       *pgxpool.Pool
	perMinute  int
	generators map[string]func(context.Context, uuid.UUID, []byte) (Response, error)
}

func NewJobQueue(pool *pgxpool.Pool, perMinute int) *JobQueue {
	return &JobQueue{pool: pool, perMinute: max(1, perMinute), generators: make(map[string]func(context.Context, uuid.UUID, []byte) (Response, error))}
}

func (q *JobQueue) enqueue(ctx context.Context, user uuid.UUID, feature string, input []byte) (Job, error) {
	j, err := q.insert(ctx, user, feature, input)
	if err != nil && !errors.Is(err, ErrRateLimit) {
		slog.Error("enqueue AI generation", "error", err)
		return Job{}, ErrUnavailable
	}
	return j, err
}

func (q *JobQueue) insert(ctx context.Context, user uuid.UUID, feature string, input []byte) (Job, error) {
	tx, err := q.pool.Begin(ctx)
	if err != nil {
		return Job{}, err
	}
	defer func() {
		rbCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		_ = tx.Rollback(rbCtx)
	}()
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(42799422, hashtext($1))`, user.String()); err != nil {
		return Job{}, err
	}
	var job Job
	err = tx.QueryRow(ctx, `INSERT INTO ai_generation_jobs (id, user_id, feature, request)
		SELECT $1, $2, $3, $4::jsonb
		WHERE (SELECT count(*) FROM ai_generation_jobs WHERE user_id = $2
			AND (created_at > now() - interval '1 day' OR status IN ('queued', 'running'))) < 100
		AND (SELECT count(*) FROM ai_generation_jobs WHERE user_id = $2 AND status IN ('queued', 'running')) < 12
		RETURNING `+jobColumns, uuid.New(), user, feature, string(input)).Scan(job.fields()...)
	if errors.Is(err, pgx.ErrNoRows) {
		return Job{}, ErrRateLimit
	}
	if err != nil {
		return Job{}, err
	}
	return job, tx.Commit(ctx)
}

func (q *JobQueue) list(ctx context.Context, user uuid.UUID) ([]Job, error) {
	rows, err := q.pool.Query(ctx, `SELECT `+jobColumns+` FROM ai_generation_jobs
		WHERE user_id = $1 AND created_at > now() - interval '1 day' ORDER BY created_at DESC LIMIT 100`, user)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]Job, 0)
	for rows.Next() {
		var job Job
		if err := rows.Scan(job.fields()...); err != nil {
			return nil, err
		}
		out = append(out, job)
	}
	return out, rows.Err()
}

func (q *JobQueue) get(ctx context.Context, user, id uuid.UUID) (Job, error) {
	var job Job
	err := q.pool.QueryRow(ctx, `SELECT `+jobColumns+`, request, result FROM ai_generation_jobs
		WHERE user_id = $1 AND id = $2 AND created_at > now() - interval '1 day'`, user, id).
		Scan(append(job.fields(), &job.Request, &job.Result)...)
	return job, err
}

func (q *JobQueue) Run(ctx context.Context) {
	features := make([]string, 0, len(q.generators))
	for feature := range q.generators {
		features = append(features, feature)
	}
	ticker := time.NewTicker(3 * time.Second)
	defer ticker.Stop()
	var nextCleanup time.Time
	for ctx.Err() == nil {
		if time.Now().After(nextCleanup) {
			q.cleanup(ctx)
			nextCleanup = time.Now().Add(time.Minute)
		}
		if len(features) > 0 && q.runNext(ctx, features) {
			continue
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (q *JobQueue) runNext(ctx context.Context, features []string) bool {
	var id, user uuid.UUID
	var feature string
	var input []byte
	err := q.pool.QueryRow(ctx, `UPDATE ai_generation_jobs SET status = 'running', started_at = clock_timestamp()
		WHERE id = (SELECT j.id FROM ai_generation_jobs j
			WHERE j.status = 'queued' AND j.feature = ANY($1::text[])
			AND j.created_at > now() - interval '1 day'
			AND (SELECT count(*) FROM ai_generation_logs l WHERE l.user_id = j.user_id
				AND l.created_at >= now() - interval '1 minute') < $2
			ORDER BY j.created_at, j.id LIMIT 1 FOR UPDATE OF j SKIP LOCKED)
		RETURNING id, user_id, feature, request`, features, q.perMinute).Scan(&id, &user, &feature, &input)
	if err != nil {
		if !errors.Is(err, pgx.ErrNoRows) && ctx.Err() == nil {
			slog.Error("claim AI generation job", "error", err)
		}
		return false
	}
	jobCtx, cancel := context.WithTimeout(ctx, 150*time.Second)
	var res Response
	var runErr error
	func() {
		defer func() {
			if r := recover(); r != nil {
				slog.Error("AI generator panicked", "job_id", id, "feature", feature, "panic", r, "stack", string(debug.Stack()))
				runErr = ErrUnavailable
			}
		}()
		res, runErr = q.generators[feature](jobCtx, user, input)
	}()
	cancel()
	status := "completed"
	var code, message string
	var result any
	if runErr == nil {
		encoded, err := json.Marshal(res)
		if err != nil {
			runErr = ErrUnavailable
		} else {
			result = string(encoded)
		}
	}
	if runErr != nil {
		status = "failed"
		_, code = generationError(runErr)
		message = runErr.Error()
		if ctx.Err() != nil {
			code, message = "interrupted", "Server berhenti ketika generasi sedang berjalan."
		}
	}
	finish, stop := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer stop()
	if _, err := q.pool.Exec(finish, `UPDATE ai_generation_jobs
		SET status = $2, result = $3::jsonb, error_code = NULLIF($4, ''), error_message = NULLIF($5, ''),
			finished_at = clock_timestamp() WHERE id = $1 AND status = 'running'`, id, status, result, code, message); err != nil {
		slog.Error("finish AI generation job", "id", id, "error", err)
	}
	return true
}

func (q *JobQueue) cleanup(ctx context.Context) {
	_, err := q.pool.Exec(ctx, `UPDATE ai_generation_jobs SET status = 'failed', error_code = 'interrupted',
		error_message = 'Generasi terputus. Ajukan kembali jika diperlukan.', finished_at = clock_timestamp()
		WHERE status = 'running' AND started_at < now() - interval '3 minutes'`)
	if err != nil {
		if ctx.Err() == nil {
			slog.Error("mark interrupted AI jobs", "error", err)
		}
		return
	}
	if _, err := q.pool.Exec(ctx, `DELETE FROM ai_generation_jobs WHERE created_at <= now() - interval '1 day'
		AND status <> 'running'`); err != nil && ctx.Err() == nil {
		slog.Error("expire AI generation jobs", "error", err)
	}
}
