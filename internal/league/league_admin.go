package league

import (
	"context"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"nihon-no-hikari-api/pkg/utils"
)

type adminMember struct {
	UserID      uuid.UUID `json:"user_id"`
	DisplayName string    `json:"display_name"`
	Tier        int       `json:"tier"`
	GroupID     int64     `json:"group_id"`
	XP          int64     `json:"xp"`
	Withdrawn   bool      `json:"withdrawn"`
	Flagged     bool      `json:"flagged"`
}

type adminPeriod struct {
	StartsAt  time.Time  `json:"starts_at"`
	SettledAt *time.Time `json:"settled_at"`
	Groups    int        `json:"groups"`
	Players   int        `json:"players"`
}

func (s *Service) adminMembers(c fiber.Ctx) error {
	pagination := utils.ParsePaginationParams(c)
	flagged := strings.HasSuffix(c.Path(), "/flags")
	items, total, err := s.repo.adminMembersQuery(c.Context(), pagination, flagged)
	return respond(c, fiber.Map{"items": items, "meta": utils.BuildPaginationMeta(pagination, total)}, err)
}

func (r Repository) adminMembersQuery(ctx context.Context, p utils.PaginationParams, flagged bool) ([]adminMember, int, error) {
	// Review flag only. Valid activity earns points until a moderator records a decision.
	const source = `
        FROM league_memberships m JOIN league_groups g ON g.id=m.group_id
        JOIN users u ON u.id=m.user_id
        LEFT JOIN LATERAL (
            SELECT count(*)>20 AS flagged FROM league_xp_events e
            WHERE e.user_id=m.user_id AND e.starts_at=m.starts_at AND e.processed
              AND e.earned_at>clock_timestamp()-interval '5 minutes'
        ) signals ON true
        WHERE m.starts_at=league_week(now()) AND u.display_name ILIKE '%'||$1||'%'
          AND (NOT $2 OR signals.flagged)
    `
	q := r.querier(ctx)
	var total int
	if err := q.QueryRow(ctx, "SELECT count(*)"+source, p.Search, flagged).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := q.Query(ctx, `
        SELECT m.user_id,u.display_name,g.tier,g.id,m.xp,m.withdrawn,signals.flagged
    `+source+" ORDER BY signals.flagged DESC,m.xp DESC,m.user_id LIMIT $3 OFFSET $4", p.Search, flagged, p.Limit, p.Offset())
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	items := []adminMember{}
	for rows.Next() {
		var m adminMember
		if err := rows.Scan(&m.UserID, &m.DisplayName, &m.Tier, &m.GroupID, &m.XP, &m.Withdrawn, &m.Flagged); err != nil {
			return nil, 0, err
		}
		items = append(items, m)
	}
	return items, total, rows.Err()
}

func (s *Service) adminPeriods(c fiber.Ctx) error {
	p := utils.ParsePaginationParams(c)
	items, err := s.repo.periods(c.Context(), p)
	return respond(c, items, err)
}

func (r Repository) periods(ctx context.Context, p utils.PaginationParams) ([]adminPeriod, error) {
	rows, err := r.querier(ctx).Query(ctx, `
        SELECT p.starts_at,p.settled_at,count(DISTINCT g.id),count(m.user_id)
        FROM league_periods p LEFT JOIN league_groups g ON g.starts_at=p.starts_at
        LEFT JOIN league_memberships m ON m.group_id=g.id
        GROUP BY p.starts_at ORDER BY p.starts_at DESC LIMIT $1 OFFSET $2
    `, p.Limit, p.Offset())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []adminPeriod{}
	for rows.Next() {
		var item adminPeriod
		if err := rows.Scan(&item.StartsAt, &item.SettledAt, &item.Groups, &item.Players); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}
