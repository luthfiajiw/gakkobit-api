package notification

import (
	"context"
	"errors"
	"time"

	"nihon-no-hikari-api/pkg/db"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Repository interface {
	TryAcquireWorkerLock(ctx context.Context) (release func(context.Context), acquired bool, err error)
	FindReminderCandidates(ctx context.Context, now time.Time, limit int) ([]ReminderCandidate, error)
	RecordLog(ctx context.Context, record LogRecord) error
	DisableReminderByUserID(ctx context.Context, userID uuid.UUID) error
}

type dbRepository struct {
	pool *pgxpool.Pool
	q    db.Querier
}

func NewRepository(pool *pgxpool.Pool) Repository {
	return &dbRepository{pool: pool, q: pool}
}

func (r *dbRepository) TryAcquireWorkerLock(ctx context.Context) (func(context.Context), bool, error) {
	if r.pool == nil {
		return nil, false, errors.New("database pool is not configured")
	}
	conn, err := r.pool.Acquire(ctx)
	if err != nil {
		return nil, false, err
	}

	var acquired bool
	if err := conn.QueryRow(ctx, `SELECT pg_try_advisory_lock(hashtext($1))`, advisoryLockKey).Scan(&acquired); err != nil {
		conn.Release()
		return nil, false, err
	}
	if !acquired {
		conn.Release()
		return nil, false, nil
	}

	release := func(unlockCtx context.Context) {
		_, _ = conn.Exec(unlockCtx, `SELECT pg_advisory_unlock(hashtext($1))`, advisoryLockKey)
		conn.Release()
	}
	return release, true, nil
}

func (r *dbRepository) FindReminderCandidates(ctx context.Context, now time.Time, limit int) ([]ReminderCandidate, error) {
	if limit <= 0 {
		limit = BatchLimit
	}

	rows, err := r.q.Query(ctx, `
		WITH user_clock AS (
			SELECT
				u.id,
				u.email,
				u.display_name,
				u.timezone,
				u.email_reminder_hour,
				EXTRACT(HOUR FROM ($1::timestamptz AT TIME ZONE u.timezone))::int AS local_hour,
				(($1::timestamptz AT TIME ZONE u.timezone) - interval '4 hours')::date AS local_day
			FROM users u
			WHERE u.email_reminder_enabled = true
		),
		windowed AS (
			SELECT
				uc.id,
				uc.email,
				uc.display_name,
				uc.local_day,
				(((uc.local_day + 1)::timestamp + interval '4 hours') AT TIME ZONE uc.timezone) AS day_end_utc
			FROM user_clock uc
			WHERE ((uc.local_hour - uc.email_reminder_hour + 24) % 24) < 2
			  AND NOT EXISTS (
				SELECT 1
				FROM notification_logs nl
				WHERE nl.user_id = uc.id
				  AND nl.kind = $2
				  AND nl.local_day = uc.local_day
			  )
			  AND NOT EXISTS (
				SELECT 1
				FROM activity_events ae
				WHERE ae.user_id = uc.id
				  AND ae.local_day = uc.local_day
				  AND ae.kind <> 'backfill'
			  )
		),
		scored AS (
			SELECT
				w.id,
				w.email,
				w.display_name,
				w.local_day,
				COALESCE((
					SELECT COUNT(*)::int
					FROM srs_cards c
					LEFT JOIN kotoba_topics t ON c.source_type = 'kotoba_topic' AND t.id = c.source_id
					LEFT JOIN kanji k ON c.item_type = 'kanji' AND k.id = c.item_id
					LEFT JOIN grammar_points gp ON c.item_type = 'grammar' AND gp.id = c.item_id
					LEFT JOIN grammar_topics gt ON gt.id = gp.topic_id
					WHERE c.user_id = w.id
					  AND (
						(c.item_type = 'vocabulary' AND t.is_active AND t.is_visible)
						OR (c.item_type = 'kanji' AND k.is_published)
						OR (c.item_type = 'grammar' AND gp.is_published AND gt.is_published)
					  )
					  AND c.introduced_at IS NOT NULL
					  AND c.due_at < w.day_end_utc
				), 0) AS due_count,
				COALESCE(us.current_streak, 0) AS current_streak,
				(COALESCE(us.current_streak, 0) > 0 AND us.streak_anchored_day = (w.local_day - 1)) AS streak_at_risk
			FROM windowed w
			LEFT JOIN user_streaks us ON us.user_id = w.id
		)
		SELECT
			id,
			email,
			display_name,
			local_day,
			due_count,
			current_streak,
			streak_at_risk
		FROM scored
		WHERE due_count >= $3 OR streak_at_risk
		ORDER BY id ASC
		LIMIT $4
	`, now.UTC(), KindDailyReminder, MinDueForReminder, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	candidates := make([]ReminderCandidate, 0)
	for rows.Next() {
		var c ReminderCandidate
		if err := rows.Scan(
			&c.UserID,
			&c.Email,
			&c.DisplayName,
			&c.LocalDay,
			&c.DueCount,
			&c.CurrentStreak,
			&c.StreakAtRisk,
		); err != nil {
			return nil, err
		}
		candidates = append(candidates, c)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return candidates, nil
}

func (r *dbRepository) RecordLog(ctx context.Context, record LogRecord) error {
	id := record.ID
	if id == uuid.Nil {
		id = uuid.New()
	}
	dayStr := record.LocalDay.UTC().Format("2006-01-02")
	_, err := r.q.Exec(ctx, `
		INSERT INTO notification_logs (id, user_id, kind, local_day, reason, sent_at, status, error_message)
		VALUES ($1, $2, $3, $4::date, $5, $6, $7, $8)
		ON CONFLICT (user_id, kind, local_day) DO NOTHING
	`, id, record.UserID, record.Kind, dayStr, record.Reason, record.SentAt.UTC(), record.Status, record.ErrorMessage)
	return err
}

func (r *dbRepository) DisableReminderByUserID(ctx context.Context, userID uuid.UUID) error {
	_, err := r.q.Exec(ctx, `
		UPDATE users
		SET email_reminder_enabled = false,
		    updated_at = NOW()
		WHERE id = $1
	`, userID)
	return err
}
