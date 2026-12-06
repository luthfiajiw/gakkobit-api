package activity

import (
	"context"
	"errors"
	"time"

	"nihon-no-hikari-api/pkg/db"
	"nihon-no-hikari-api/pkg/utils"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Repository interface {
	UseTx(tx pgx.Tx) Repository
	GetUserSettings(ctx context.Context, userID uuid.UUID) (UserSettings, error)
	EnsureAndLockStreak(ctx context.Context, userID uuid.UUID) (StreakState, error)
	UpdateStreak(ctx context.Context, userID uuid.UUID, state StreakState) error
	InsertFreezeDays(ctx context.Context, userID uuid.UUID, days []time.Time) error
	HasEventByKindAndRef(ctx context.Context, userID uuid.UUID, kind string, refID uuid.UUID) (bool, error)
	InsertEventIfNotExists(ctx context.Context, id uuid.UUID, userID uuid.UUID, kind string, refID *uuid.UUID, xp int16, localDay time.Time, idempotencyKey string, createdAt time.Time) (bool, error)
	SumTodayXP(ctx context.Context, userID uuid.UUID, localDay time.Time) (int, error)
	ListHeatmapEntries(ctx context.Context, userID uuid.UUID, startDate, endDate time.Time) ([]HeatmapEntry, error)
	GetLearningProgress(ctx context.Context, userID uuid.UUID, localDay time.Time, speakingDailyLimit int) (LearningProgress, error)
}

type dbRepository struct {
	q db.Querier
}

func NewRepository(pool *pgxpool.Pool) Repository {
	return &dbRepository{q: pool}
}

func (r *dbRepository) UseTx(tx pgx.Tx) Repository {
	return &dbRepository{q: tx}
}

func (r *dbRepository) GetUserSettings(ctx context.Context, userID uuid.UUID) (UserSettings, error) {
	var s UserSettings
	var goal int16
	err := r.q.QueryRow(ctx, `
		SELECT timezone, daily_xp_goal
		FROM users
		WHERE id = $1
	`, userID).Scan(&s.Timezone, &goal)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return UserSettings{}, utils.ErrUserNotFound
		}
		return UserSettings{}, err
	}
	s.DailyXPGoal = int(goal)
	return s, nil
}

func (r *dbRepository) EnsureAndLockStreak(ctx context.Context, userID uuid.UUID) (StreakState, error) {
	if _, err := r.q.Exec(ctx, `
		INSERT INTO user_streaks (user_id)
		VALUES ($1)
		ON CONFLICT (user_id) DO NOTHING
	`, userID); err != nil {
		return StreakState{}, err
	}

	var state StreakState
	err := r.q.QueryRow(ctx, `
		SELECT current_streak, longest_streak, last_active_day, streak_anchored_day, freezes_available, last_freeze_milestone
		FROM user_streaks
		WHERE user_id = $1
		FOR UPDATE
	`, userID).Scan(
		&state.CurrentStreak,
		&state.LongestStreak,
		&state.LastActiveDay,
		&state.StreakAnchoredDay,
		&state.FreezesAvailable,
		&state.LastFreezeMilestone,
	)
	if err != nil {
		return StreakState{}, err
	}
	return state, nil
}

func (r *dbRepository) UpdateStreak(ctx context.Context, userID uuid.UUID, state StreakState) error {
	var lastActive, anchored *string
	if state.LastActiveDay != nil {
		s := dateOnly(*state.LastActiveDay).Format("2006-01-02")
		lastActive = &s
	}
	if state.StreakAnchoredDay != nil {
		s := dateOnly(*state.StreakAnchoredDay).Format("2006-01-02")
		anchored = &s
	}
	_, err := r.q.Exec(ctx, `
		UPDATE user_streaks
		SET current_streak = $2,
		    longest_streak = $3,
		    last_active_day = $4::date,
		    streak_anchored_day = $5::date,
		    freezes_available = $6,
		    last_freeze_milestone = $7,
		    updated_at = now()
		WHERE user_id = $1
	`, userID, state.CurrentStreak, state.LongestStreak, lastActive, anchored, state.FreezesAvailable, state.LastFreezeMilestone)
	return err
}

func (r *dbRepository) InsertFreezeDays(ctx context.Context, userID uuid.UUID, days []time.Time) error {
	for _, d := range days {
		dayStr := dateOnly(d).Format("2006-01-02")
		if _, err := r.q.Exec(ctx, `
			INSERT INTO streak_freeze_days (user_id, day)
			VALUES ($1, $2::date)
			ON CONFLICT (user_id, day) DO NOTHING
		`, userID, dayStr); err != nil {
			return err
		}
	}
	return nil
}

func (r *dbRepository) HasEventByKindAndRef(ctx context.Context, userID uuid.UUID, kind string, refID uuid.UUID) (bool, error) {
	var exists bool
	err := r.q.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1
			FROM activity_events
			WHERE user_id = $1 AND kind = $2 AND ref_id = $3
		)
	`, userID, kind, refID).Scan(&exists)
	return exists, err
}

func (r *dbRepository) InsertEventIfNotExists(ctx context.Context, id uuid.UUID, userID uuid.UUID, kind string, refID *uuid.UUID, xp int16, localDay time.Time, idempotencyKey string, createdAt time.Time) (bool, error) {
	dayStr := dateOnly(localDay).Format("2006-01-02")
	var insertedID uuid.UUID
	err := r.q.QueryRow(ctx, `
		INSERT INTO activity_events (id, user_id, kind, ref_id, xp, local_day, idempotency_key, created_at)
		VALUES ($1, $2, $3, $4, $5, $6::date, $7, $8)
		ON CONFLICT (user_id, idempotency_key) DO NOTHING
		RETURNING id
	`, id, userID, kind, refID, xp, dayStr, idempotencyKey, createdAt).Scan(&insertedID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

func (r *dbRepository) SumTodayXP(ctx context.Context, userID uuid.UUID, localDay time.Time) (int, error) {
	dayStr := dateOnly(localDay).Format("2006-01-02")
	var sum int
	err := r.q.QueryRow(ctx, `
		SELECT COALESCE(SUM(xp), 0)::int
		FROM activity_events
		WHERE user_id = $1 AND local_day = $2::date
	`, userID, dayStr).Scan(&sum)
	return sum, err
}

func (r *dbRepository) ListHeatmapEntries(ctx context.Context, userID uuid.UUID, startDate, endDate time.Time) ([]HeatmapEntry, error) {
	startStr := dateOnly(startDate).Format("2006-01-02")
	endStr := dateOnly(endDate).Format("2006-01-02")

	rows, err := r.q.Query(ctx, `
		WITH ev AS (
			SELECT
				local_day AS day,
				COALESCE(SUM(xp), 0)::int AS xp,
				COUNT(*)::int AS event_count,
				BOOL_OR(kind = 'backfill') AS has_backfill
			FROM activity_events
			WHERE user_id = $1 AND local_day BETWEEN $2::date AND $3::date
			GROUP BY local_day
		),
		fr AS (
			SELECT day
			FROM streak_freeze_days
			WHERE user_id = $1 AND day BETWEEN $2::date AND $3::date
		)
		SELECT
			COALESCE(ev.day, fr.day) AS day,
			COALESCE(ev.xp, 0)::int AS xp,
			COALESCE(ev.event_count, 0)::int AS event_count,
			(fr.day IS NOT NULL) AS frozen,
			COALESCE(ev.has_backfill, false) AS has_backfill
		FROM ev
		FULL OUTER JOIN fr ON fr.day = ev.day
		ORDER BY day ASC
	`, userID, startStr, endStr)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	entries := make([]HeatmapEntry, 0)
	for rows.Next() {
		var day time.Time
		var e HeatmapEntry
		if err := rows.Scan(&day, &e.XP, &e.EventCount, &e.Frozen, &e.HasBackfill); err != nil {
			return nil, err
		}
		e.Date = dateOnly(day).Format("2006-01-02")
		entries = append(entries, e)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return entries, nil
}

func (r *dbRepository) GetLearningProgress(ctx context.Context, userID uuid.UUID, localDay time.Time, speakingDailyLimit int) (LearningProgress, error) {
	dayStr := dateOnly(localDay).Format("2006-01-02")
	var out LearningProgress
	err := r.q.QueryRow(ctx, `
		SELECT
			(
				SELECT COUNT(*)::int
				FROM srs_cards c
				JOIN kotoba_vocabularies v ON v.id = c.item_id
				JOIN kotoba_topics t ON t.id = v.topic_id
				WHERE c.user_id = $1 AND c.item_type = 'vocabulary' AND t.is_active = true AND t.is_visible = true
			) AS kotoba_enrolled,
			(
				SELECT COUNT(*)::int
				FROM srs_cards c
				JOIN kotoba_vocabularies v ON v.id = c.item_id
				JOIN kotoba_topics t ON t.id = v.topic_id
				WHERE c.user_id = $1 AND c.item_type = 'vocabulary' AND t.is_active = true AND t.is_visible = true
				  AND c.state = 2 AND c.stability >= $3
			) AS kotoba_mastered,
			(
				SELECT COUNT(*)::int
				FROM srs_cards c
				JOIN kanji k ON k.id = c.item_id
				WHERE c.user_id = $1 AND c.item_type = 'kanji' AND k.is_published = true
			) AS kanji_enrolled,
			(
				SELECT COUNT(*)::int
				FROM srs_cards c
				JOIN kanji k ON k.id = c.item_id
				WHERE c.user_id = $1 AND c.item_type = 'kanji' AND k.is_published = true
				  AND c.state = 2 AND c.stability >= $3
			) AS kanji_mastered,
			(
				SELECT COUNT(*)::int
				FROM kanji
				WHERE is_published = true
			) AS kanji_total_published,
			(
				SELECT COUNT(*)::int
				FROM srs_cards c
				JOIN grammar_points gp ON gp.id = c.item_id
				JOIN grammar_topics gt ON gt.id = gp.topic_id
				WHERE c.user_id = $1 AND c.item_type = 'grammar' AND gp.is_published = true AND gt.is_published = true
			) AS grammar_enrolled,
			(
				SELECT COUNT(*)::int
				FROM srs_cards c
				JOIN grammar_points gp ON gp.id = c.item_id
				JOIN grammar_topics gt ON gt.id = gp.topic_id
				WHERE c.user_id = $1 AND c.item_type = 'grammar' AND gp.is_published = true AND gt.is_published = true
				  AND c.state = 2 AND c.stability >= $3
			) AS grammar_mastered,
			(
				SELECT COUNT(*)::int
				FROM grammar_points gp
				JOIN grammar_topics gt ON gt.id = gp.topic_id
				WHERE gp.is_published = true AND gt.is_published = true
			) AS grammar_total_published,
			(
				SELECT COUNT(DISTINCT r.id)::int
				FROM readings r
				JOIN activity_events ae ON ae.ref_id = r.id
				WHERE r.is_published = true AND ae.user_id = $1 AND ae.kind = 'reading_complete'
			) AS reading_completed,
			(
				SELECT COUNT(*)::int
				FROM readings
				WHERE is_published = true
			) AS reading_total_published,
			(
				SELECT COUNT(DISTINCT ls.id)::int
				FROM listening_sets ls
				JOIN listening_attempts la ON la.set_id = ls.id
				WHERE ls.is_published = true AND la.user_id = $1 AND la.submitted_at IS NOT NULL
			) AS listening_completed_sets,
			(
				SELECT COUNT(*)::int
				FROM listening_sets
				WHERE is_published = true
			) AS listening_total_published_sets,
			(
				SELECT COUNT(*)::int
				FROM speaking_best_scores
				WHERE user_id = $1
			) AS speaking_practiced_items,
			(
				SELECT COALESCE(ROUND(AVG(best_overall_score)::numeric, 2), 0)::float8
				FROM speaking_best_scores
				WHERE user_id = $1
			) AS speaking_average_best_score,
			(
				SELECT COALESCE(
					(SELECT used_count FROM speaking_daily_usage WHERE user_id = $1 AND local_day = $2::date),
					0
				)::int
			) AS speaking_daily_quota_used
	`, userID, dayStr, MasteryStabilityDays).Scan(
		&out.Kotoba.EnrolledCards,
		&out.Kotoba.MasteredCards,
		&out.Kanji.EnrolledCards,
		&out.Kanji.MasteredCards,
		&out.Kanji.TotalPublished,
		&out.Grammar.EnrolledCards,
		&out.Grammar.MasteredCards,
		&out.Grammar.TotalPublished,
		&out.Reading.CompletedCount,
		&out.Reading.TotalPublished,
		&out.Listening.CompletedSets,
		&out.Listening.TotalPublishedSets,
		&out.Speaking.PracticedItems,
		&out.Speaking.AverageBestScore,
		&out.Speaking.DailyQuotaUsed,
	)
	if err != nil {
		return LearningProgress{}, err
	}
	out.Speaking.DailyQuotaLimit = speakingDailyLimit
	return out, nil
}
