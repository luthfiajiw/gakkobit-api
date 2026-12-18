package league

import (
	"errors"
	"log/slog"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"nihon-no-hikari-api/pkg/middleware"
	"nihon-no-hikari-api/pkg/utils"
)

func RegisterRoutes(app *fiber.App, svc *Service, auth middleware.Middleware) {
	group := app.Group("/api/v1/leagues", auth.AuthMiddleware())
	group.Get("/tiers", func(c fiber.Ctx) error { return respond(c, tiers, nil) })
	current := func(c fiber.Ctx) error {
		board, err := svc.repo.board(c.Context(), c.Locals(utils.UserIDKey).(uuid.UUID))
		return respond(c, board, err)
	}
	group.Get("/current", current)
	group.Get("/current/leaderboard", current)
	group.Get("/history", func(c fiber.Ctx) error {
		result, err := svc.repo.history(c.Context(), c.Locals(utils.UserIDKey).(uuid.UUID))
		return respond(c, result, err)
	})
	group.Put("/participation", func(c fiber.Ctx) error {
		var input struct {
			Enabled *bool `json:"enabled"`
		}
		if c.Bind().Body(&input) != nil || input.Enabled == nil {
			return c.Status(400).JSON(utils.ErrorRes{Error: "Pilihan partisipasi wajib diisi."})
		}
		user := c.Locals(utils.UserIDKey).(uuid.UUID)
		if err := svc.setParticipation(c.Context(), user, *input.Enabled); err != nil {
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
