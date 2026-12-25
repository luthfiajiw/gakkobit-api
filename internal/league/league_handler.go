package league

import (
	"errors"
	"log/slog"

	"github.com/gofiber/fiber/v3"
	"github.com/jackc/pgx/v5"
	"nihon-no-hikari-api/pkg/middleware"
	"nihon-no-hikari-api/pkg/utils"
)

func RegisterRoutes(app *fiber.App, svc *Service, auth middleware.Middleware) {
	group := app.Group("/api/v1/leagues", auth.AuthMiddleware())
	group.Get("/tiers", func(c fiber.Ctx) error { return respond(c, tiers, nil) })
	current := func(c fiber.Ctx) error {
		user, ok := utils.GetUserID(c)
		if !ok {
			return c.Status(401).JSON(utils.ErrorRes{Error: "Pengguna tidak terautentikasi."})
		}
		board, err := svc.GetBoard(c.Context(), user)
		return respond(c, board, err)
	}
	group.Get("/current", current)
	group.Get("/current/leaderboard", current)
	group.Get("/history", func(c fiber.Ctx) error {
		user, ok := utils.GetUserID(c)
		if !ok {
			return c.Status(401).JSON(utils.ErrorRes{Error: "Pengguna tidak terautentikasi."})
		}
		result, err := svc.GetHistory(c.Context(), user)
		return respond(c, result, err)
	})
	group.Put("/participation", func(c fiber.Ctx) error {
		user, ok := utils.GetUserID(c)
		if !ok {
			return c.Status(401).JSON(utils.ErrorRes{Error: "Pengguna tidak terautentikasi."})
		}
		var input struct {
			Enabled *bool `json:"enabled"`
		}
		if c.Bind().Body(&input) != nil || input.Enabled == nil {
			return c.Status(400).JSON(utils.ErrorRes{Error: "Pilihan partisipasi wajib diisi."})
		}
		if err := svc.SetParticipation(c.Context(), user, *input.Enabled); err != nil {
			return respond(c, nil, err)
		}
		return current(c)
	})
	admin := app.Group("/api/v1/admin/leagues", auth.AuthMiddleware(), auth.RequireRole("Admin"))
	admin.Get("/memberships", svc.adminMembers)
	admin.Get("/periods", svc.adminPeriods)
	admin.Get("/flags", svc.adminMembers)
	admin.Post("/memberships/:user/moderate", svc.moderate)
}

func respond(c fiber.Ctx, data any, err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return c.Status(404).JSON(utils.ErrorRes{Error: "Keanggotaan aktif tidak ditemukan."})
	}
	if err != nil {
		slog.Error("league request", "error", err)
		return c.Status(500).JSON(utils.ErrorRes{Error: "Data liga gagal diproses."})
	}
	return c.JSON(fiber.Map{"success": true, "data": data})
}
