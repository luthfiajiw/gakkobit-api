package achievement

import (
	"log/slog"
	"slices"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"nihon-no-hikari-api/pkg/middleware"
	"nihon-no-hikari-api/pkg/utils"
)

func (s *Service) RegisterRoutes(app *fiber.App, auth middleware.Middleware) {
	admin := app.Group("/api/v1/admin/achievements", auth.AuthMiddleware(), auth.RequireRole("Admin"))
	admin.Get("", s.adminCatalog)
	admin.Patch("/:code", s.adminTargets)
	group := app.Group("/api/v1/achievements", auth.AuthMiddleware())
	group.Get("", func(c fiber.Ctx) error {
		items, err := s.list(c.Context(), userID(c))
		return response(c, items, err)
	})
	group.Get("/unseen", func(c fiber.Ctx) error {
		items, err := s.list(c.Context(), userID(c))
		unseen := []Achievement{}
		for _, item := range items {
			if slices.ContainsFunc(item.Awards, func(a Award) bool { return !a.Seen }) {
				unseen = append(unseen, item)
			}
		}
		return response(c, unseen, err)
	})
	group.Post("/acknowledge", func(c fiber.Ctx) error {
		var input struct {
			Awards []Award `json:"awards"`
		}
		if c.Bind().Body(&input) != nil || len(input.Awards) > 100 {
			return c.Status(400).JSON(utils.ErrorRes{Error: "Daftar penghargaan tidak valid."})
		}
		return response(c, nil, s.repo.seen(c.Context(), userID(c), input.Awards))
	})
	group.Put("/showcase", func(c fiber.Ctx) error {
		var input struct {
			Codes []string `json:"codes"`
		}
		if c.Bind().Body(&input) != nil || input.Codes == nil || len(input.Codes) > 3 {
			return c.Status(400).JSON(utils.ErrorRes{Error: "Pilih maksimal tiga pencapaian."})
		}
		for i, code := range input.Codes {
			if slices.Contains(input.Codes[:i], code) {
				return c.Status(400).JSON(utils.ErrorRes{Error: "Pencapaian pilihan harus berbeda."})
			}
		}
		saved, err := s.repo.saveShowcase(c.Context(), userID(c), input.Codes)
		if err == nil && !saved {
			return c.Status(422).JSON(utils.ErrorRes{Error: "Pencapaian belum dimiliki."})
		}
		return response(c, input.Codes, err)
	})
	group.Get("/:code", func(c fiber.Ctx) error {
		items, err := s.list(c.Context(), userID(c))
		if err != nil {
			return response(c, nil, err)
		}
		for _, item := range items {
			if item.Code == c.Params("code") {
				return response(c, item, nil)
			}
		}
		return c.Status(404).JSON(utils.ErrorRes{Error: "Pencapaian tidak ditemukan."})
	})
}

func userID(c fiber.Ctx) uuid.UUID { return c.Locals(utils.UserIDKey).(uuid.UUID) }

func response(c fiber.Ctx, data any, err error) error {
	if err != nil {
		slog.Error("achievement request", "error", err)
		return c.Status(500).JSON(utils.ErrorRes{Error: "Pencapaian gagal diproses."})
	}
	return c.JSON(fiber.Map{"success": true, "data": data})
}
