package league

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

func (r Repository) lock(ctx context.Context) error {
	_, err := r.querier(ctx).Exec(ctx, "SELECT pg_advisory_xact_lock(40041)")
	return err
}

func (r Repository) participation(ctx context.Context, user uuid.UUID, enabled bool) error {
	q := r.querier(ctx)
	if _, err := q.Exec(ctx, `
        INSERT INTO league_players(user_id,opted_in) VALUES ($1,$2)
        ON CONFLICT(user_id) DO UPDATE SET opted_in=excluded.opted_in
    `, user, enabled); err != nil {
		return err
	}
	if enabled {
		return nil
	}
	if _, err := q.Exec(ctx, `
        UPDATE league_xp_events SET processed=true
        WHERE user_id=$1 AND starts_at=league_week(clock_timestamp()) AND NOT processed
    `, user); err != nil {
		return err
	}
	_, err := q.Exec(ctx, `
        UPDATE league_memberships SET withdrawn=true
        WHERE user_id=$1 AND starts_at=league_week(clock_timestamp()) AND final_rank IS NULL
    `, user)
	return err
}

func (r Repository) board(ctx context.Context, user uuid.UUID) (Board, error) {
	q := r.querier(ctx)
	var b Board
	var tier int
	b.Entries = []Entry{}
	err := q.QueryRow(ctx, `
        SELECT COALESCE(p.opted_in,false), COALESCE(p.tier,1), league_week(now()), now()
        FROM (SELECT $1::uuid AS id) u LEFT JOIN league_players p ON p.user_id=u.id
    `, user).Scan(&b.Enabled, &tier, &b.StartsAt, &b.ServerTime)
	if err != nil {
		return b, err
	}
	b.EndsAt = b.StartsAt.AddDate(0, 0, 7)
	b.Tier = tierName(tier)
	if !b.Enabled {
		return b, nil
	}
	rows, err := q.Query(ctx, `
        SELECT u.display_name, sp.username, u.avatar_url, m.xp, m.user_id=$1, g.tier
        FROM league_memberships mine
        JOIN league_groups g ON g.id=mine.group_id
        JOIN league_memberships m ON m.group_id=g.id AND NOT m.withdrawn
        JOIN users u ON u.id=m.user_id
        LEFT JOIN social_profiles sp ON sp.user_id=m.user_id
        WHERE mine.user_id=$1 AND mine.starts_at=$2 AND NOT mine.withdrawn
        ORDER BY m.xp DESC, m.score_at, m.joined_at, m.user_id
    `, user, b.StartsAt)
	if err != nil {
		return b, err
	}
	defer rows.Close()
	for rows.Next() {
		var e Entry
		if err := rows.Scan(&e.DisplayName, &e.Username, &e.AvatarURL, &e.XP, &e.IsCurrentUser, &tier); err != nil {
			return b, err
		}
		e.Rank = len(b.Entries) + 1
		b.Entries = append(b.Entries, e)
	}
	b.Tier = tierName(tier)
	up, down := zones(len(b.Entries), tier)
	for i := range b.Entries {
		b.Entries[i].Zone = "stay"
		if i < up {
			b.Entries[i].Zone = "promotion"
		}
		if i >= len(b.Entries)-down {
			b.Entries[i].Zone = "demotion"
		}
	}
	return b, rows.Err()
}

func (r Repository) history(ctx context.Context, user uuid.UUID) ([]Result, error) {
	rows, err := r.querier(ctx).Query(ctx, `
        SELECT m.starts_at,g.tier,m.final_tier,m.final_rank,m.final_size,m.xp
        FROM league_memberships m JOIN league_groups g ON g.id=m.group_id
        WHERE m.user_id=$1 AND m.final_rank IS NOT NULL ORDER BY m.starts_at DESC
    `, user)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	results := []Result{}
	for rows.Next() {
		var item Result
		var tier, next int
		if err := rows.Scan(&item.StartsAt, &tier, &next, &item.Rank, &item.Size, &item.XP); err != nil {
			return nil, err
		}
		item.Tier, item.NextTier = tierName(tier), tierName(next)
		results = append(results, item)
	}
	return results, rows.Err()
}

func (r Repository) process(ctx context.Context) error {
	q := r.querier(ctx)
	var current time.Time
	if err := q.QueryRow(ctx, "SELECT league_week(clock_timestamp())").Scan(&current); err != nil {
		return err
	}
	// Work oldest first. Finish that week's credits before determining next week's tier.
	var week time.Time
	err := q.QueryRow(ctx, `
        SELECT min(starts_at) FROM (
            SELECT starts_at FROM league_xp_events WHERE NOT processed
            UNION ALL SELECT starts_at FROM league_periods WHERE settled_at IS NULL AND starts_at<$1
            UNION ALL SELECT $1
        ) periods
    `, current).Scan(&week)
	if err != nil {
		return err
	}

	if _, err = q.Exec(ctx, "INSERT INTO league_periods VALUES ($1,NULL) ON CONFLICT DO NOTHING", week); err != nil {
		return err
	}
	// Consume each credit in order so first activities determine group placement.
	if _, err = q.Exec(ctx, `SELECT apply_league_credits($1,500)`, week); err != nil {
		return err
	}
	if !week.Before(current) {
		return nil
	}

	_, err = q.Exec(ctx, `SELECT settle_league_week($1)`, week)
	return err
}
