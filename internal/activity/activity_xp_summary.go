package activity

import (
	"log/slog"

	"github.com/gofiber/fiber/v3"
	"nihon-no-hikari-api/pkg/db"
	"nihon-no-hikari-api/pkg/middleware"
	"nihon-no-hikari-api/pkg/utils"
)

func RegisterXPSummary(app *fiber.App, service Service, q db.Querier, auth middleware.Middleware) {
	app.Get("/api/v1/activity/xp-summary", auth.AuthMiddleware(), func(c fiber.Ctx) error {
		user, err := getUserID(c)
		if err != nil {
			return c.Status(401).JSON(utils.ErrorRes{Error: err.Error()})
		}
		ctx := c.Context()
		today, err := service.GetToday(ctx, user)
		if err != nil {
			return xpSummaryFailure(c, err)
		}
		var total, weekly int64
		var participating bool
		err = q.QueryRow(ctx, `
            SELECT coalesce((SELECT sum(xp) FROM activity_events WHERE user_id=$1),0),
            coalesce((SELECT xp FROM league_memberships WHERE user_id=$1 AND NOT withdrawn AND starts_at=league_week(now())),0),
            coalesce((SELECT opted_in FROM league_players WHERE user_id=$1),false)
        `, user).Scan(&total, &weekly, &participating)
		if err != nil {
			return xpSummaryFailure(c, err)
		}
		return c.JSON(fiber.Map{"success": true, "data": fiber.Map{
			"total_xp": total, "daily_xp": today.XPToday, "daily_xp_goal": today.DailyXPGoal,
			"weekly_league_xp": weekly, "league_participating": participating,
			"account_level": VisibleLevel(&total),
		}})
	})
}

func xpSummaryFailure(c fiber.Ctx, err error) error {
	slog.Error("xp summary", "error", err)
	return c.Status(500).JSON(utils.ErrorRes{Error: "Ringkasan XP tidak tersedia."})
}
