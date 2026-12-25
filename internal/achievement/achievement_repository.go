package achievement

import (
	"context"
	"time"

	"github.com/google/uuid"
	"nihon-no-hikari-api/pkg/db"
)

type Repository struct{ q db.Querier }

func NewRepository(q db.Querier) Repository { return Repository{q: q} }

func (r Repository) querier(ctx context.Context) db.Querier {
	return db.GetQuerier(ctx, r.q)
}

func (r Repository) isHistoricalQueued(ctx context.Context, user uuid.UUID) (bool, error) {
	var historical bool
	err := r.querier(ctx).QueryRow(ctx, "SELECT coalesce((SELECT historical FROM achievement_refresh_queue WHERE user_id=$1),false)", user).Scan(&historical)
	return historical, err
}

func (r Repository) dequeue(ctx context.Context, user uuid.UUID, queued time.Time) error {
	_, err := r.querier(ctx).Exec(ctx, `
        DELETE FROM achievement_refresh_queue WHERE user_id=$1 AND queued_at<=$2
    `, user, queued)
	return err
}

func (r Repository) claimNextPending(ctx context.Context) (pendingRefresh, error) {
	var next pendingRefresh
	err := r.querier(ctx).QueryRow(ctx, `
        SELECT user_id,queued_at,historical FROM achievement_refresh_queue
        ORDER BY queued_at,user_id LIMIT 1 FOR UPDATE SKIP LOCKED
    `).Scan(&next.user, &next.queued, &next.historical)
	return next, err
}

func (r Repository) metrics(ctx context.Context, user uuid.UUID) (map[string]int64, error) {
	rows, err := r.querier(ctx).Query(ctx, `
        WITH metrics(code,value) AS (
            SELECT 'xp_collector',coalesce(sum(xp),0) FROM activity_events WHERE user_id=$1
            UNION ALL SELECT 'streak_warrior',longest_streak FROM user_streaks WHERE user_id=$1
            UNION ALL SELECT 'lesson_explorer',count(*) FROM user_lesson_progress WHERE user_id=$1 AND status='completed'
            UNION ALL SELECT CASE item_type WHEN 'vocabulary' THEN 'vocabulary_master' WHEN 'kanji' THEN 'kanji_master' ELSE 'grammar_master' END,
                count(*) FROM srs_cards WHERE user_id=$1 AND state=2 AND stability>=21 GROUP BY item_type
            UNION ALL SELECT 'review_champion',count(*) FROM srs_review_logs WHERE user_id=$1
            UNION ALL SELECT 'listening_expert',count(DISTINCT ref_id) FROM activity_events WHERE user_id=$1 AND kind='listening_attempt'
            UNION ALL SELECT 'exam_challenger',count(*) FROM jlpt_mock_attempts WHERE user_id=$1 AND status='submitted'
            UNION ALL SELECT 'mistake_hunter',count(*) FROM mistake_items WHERE user_id=$1 AND mastered_at IS NOT NULL
            UNION ALL SELECT 'perfect_score',count(*) FROM attempts WHERE user_id=$1 AND total_points>0 AND total_points=earned_points AND submitted_at IS NOT NULL
            UNION ALL SELECT 'course_graduate',count(*) FROM course_completions WHERE user_id=$1
            UNION ALL SELECT 'league_debut',count(*) FROM league_memberships WHERE user_id=$1
            UNION ALL SELECT 'weekly_champion',count(*) FROM league_memberships WHERE user_id=$1 AND final_rank=1 AND final_size>=10
            UNION ALL SELECT 'top_three',count(*) FROM league_memberships WHERE user_id=$1 AND final_rank<=3 AND final_size>=10
            UNION ALL SELECT 'shogun',count(*) FROM league_memberships WHERE user_id=$1 AND final_tier=8
            UNION ALL SELECT lower(l.code)||'_challenger',count(*)
                FROM jlpt_mock_attempts a JOIN jlpt_mock_packages p ON p.id=a.package_id
                JOIN levels l ON l.id=p.level_id
                WHERE a.user_id=$1 AND a.estimated_passed AND a.status='submitted' GROUP BY l.code
        ) SELECT code,value FROM metrics
    `, user)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	values := map[string]int64{}
	for rows.Next() {
		var code string
		var value int64
		if err := rows.Scan(&code, &value); err != nil {
			return nil, err
		}
		values[code] = value
	}
	values["first_step"] = values["lesson_explorer"]
	values["first_review"] = values["review_champion"]
	return values, rows.Err()
}

func (r Repository) award(ctx context.Context, user uuid.UUID, codes []string, tiers []int32, seen bool) error {
	_, err := r.querier(ctx).Exec(ctx, `
        INSERT INTO achievement_awards(user_id,code,tier,seen)
        SELECT $1,code,tier,$4 FROM unnest($2::text[],$3::int[]) AS earned(code,tier)
        ON CONFLICT DO NOTHING
    `, user, codes, tiers, seen)
	return err
}

func (r Repository) awards(ctx context.Context, user uuid.UUID) (map[string][]Award, error) {
	rows, err := r.querier(ctx).Query(ctx, `
        SELECT code,tier,earned_at,seen FROM achievement_awards WHERE user_id=$1 ORDER BY tier
    `, user)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := map[string][]Award{}
	for rows.Next() {
		var a Award
		if err := rows.Scan(&a.Code, &a.Tier, &a.EarnedAt, &a.Seen); err != nil {
			return nil, err
		}
		items[a.Code] = append(items[a.Code], a)
	}
	return items, rows.Err()
}

func (r Repository) showcase(ctx context.Context, user uuid.UUID) ([]string, error) {
	var codes []string
	err := r.querier(ctx).QueryRow(ctx, `SELECT coalesce((SELECT codes FROM achievement_showcases WHERE user_id=$1),ARRAY[]::text[])`, user).Scan(&codes)
	return codes, err
}

func (r Repository) saveShowcase(ctx context.Context, user uuid.UUID, codes []string) (bool, error) {
	result, err := r.querier(ctx).Exec(ctx, `
        INSERT INTO achievement_showcases(user_id,codes)
        SELECT $1,$2::text[]
        WHERE NOT EXISTS (SELECT FROM unnest($2::text[]) AS c(code)
        WHERE NOT EXISTS(SELECT FROM achievement_awards a WHERE a.user_id=$1 AND a.code=c.code))
        ON CONFLICT(user_id) DO UPDATE SET codes=excluded.codes
    `, user, codes)
	return result.RowsAffected() > 0, err
}

func (r Repository) seen(ctx context.Context, user uuid.UUID, awards []Award) error {
	codes, tiers := make([]string, 0, len(awards)), make([]int32, 0, len(awards))
	for _, a := range awards {
		codes = append(codes, a.Code)
		tiers = append(tiers, int32(a.Tier))
	}
	_, err := r.querier(ctx).Exec(ctx, `
        UPDATE achievement_awards a SET seen=true FROM unnest($2::text[],$3::int[]) AS selection(code,tier)
        WHERE a.user_id=$1 AND a.code=selection.code AND a.tier=selection.tier
    `, user, codes, tiers)
	return err
}
