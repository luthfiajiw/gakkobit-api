package achievement

import (
	"errors"
	"log/slog"
	"slices"

	"github.com/gofiber/fiber/v3"
	"nihon-no-hikari-api/pkg/middleware"
	"nihon-no-hikari-api/pkg/utils"
)

type Handler struct {
	service *Service
	auth    middleware.Middleware
}

func NewHandler(service *Service, auth middleware.Middleware) *Handler {
	return &Handler{service: service, auth: auth}
}

func (s *Service) RegisterRoutes(app *fiber.App, auth middleware.Middleware) {
	NewHandler(s, auth).RegisterRoutes(app)
}

func (h *Handler) RegisterRoutes(app *fiber.App) {
	admin := app.Group("/api/v1/admin/achievements", h.auth.AuthMiddleware(), h.auth.RequireRole("Admin"))
	admin.Get("", h.adminCatalog)
	admin.Patch("/:code", h.adminTargets)

	group := app.Group("/api/v1/achievements", h.auth.AuthMiddleware())
	group.Get("", h.list)
	group.Get("/unseen", h.unseen)
	group.Post("/acknowledge", h.acknowledge)
	group.Put("/showcase", h.saveShowcase)
	group.Get("/:code", h.getByCode)
}

func (h *Handler) adminCatalog(c fiber.Ctx) error {
	items, err := h.service.AdminCatalog(c.Context())
	return response(c, items, err)
}

func (h *Handler) adminTargets(c fiber.Ctx) error {
	adminID, ok := utils.GetUserID(c)
	if !ok {
		return c.Status(401).JSON(utils.ErrorRes{Error: "Pengguna tidak terautentikasi."})
	}
	var input struct {
		Targets []int64 `json:"targets"`
		Reason  string  `json:"reason"`
	}
	if c.Bind().Body(&input) != nil {
		return c.Status(400).JSON(utils.ErrorRes{Error: "Isi empat target bertingkat dan alasan perubahan."})
	}
	err := h.service.UpdateTargets(c.Context(), adminID, c.Params("code"), input.Targets, input.Reason)
	switch {
	case errors.Is(err, ErrInvalidTargets):
		return c.Status(400).JSON(utils.ErrorRes{Error: "Isi empat target bertingkat dan alasan perubahan."})
	case errors.Is(err, ErrTargetNotFound):
		return c.Status(404).JSON(utils.ErrorRes{Error: "Pencapaian bertingkat tidak ditemukan."})
	case errors.Is(err, ErrTargetOrder):
		return c.Status(400).JSON(utils.ErrorRes{Error: "Target harus positif dan meningkat pada setiap tingkat."})
	default:
		return response(c, nil, err)
	}
}

func (h *Handler) list(c fiber.Ctx) error {
	uid, ok := utils.GetUserID(c)
	if !ok {
		return c.Status(401).JSON(utils.ErrorRes{Error: "Pengguna tidak terautentikasi."})
	}
	items, err := h.service.List(c.Context(), uid)
	return response(c, items, err)
}

func (h *Handler) unseen(c fiber.Ctx) error {
	uid, ok := utils.GetUserID(c)
	if !ok {
		return c.Status(401).JSON(utils.ErrorRes{Error: "Pengguna tidak terautentikasi."})
	}
	items, err := h.service.List(c.Context(), uid)
	unseen := []Achievement{}
	for _, item := range items {
		if slices.ContainsFunc(item.Awards, func(a Award) bool { return !a.Seen }) {
			unseen = append(unseen, item)
		}
	}
	return response(c, unseen, err)
}

func (h *Handler) acknowledge(c fiber.Ctx) error {
	uid, ok := utils.GetUserID(c)
	if !ok {
		return c.Status(401).JSON(utils.ErrorRes{Error: "Pengguna tidak terautentikasi."})
	}
	var input struct {
		Awards []Award `json:"awards"`
	}
	if c.Bind().Body(&input) != nil || len(input.Awards) > 100 {
		return c.Status(400).JSON(utils.ErrorRes{Error: "Daftar penghargaan tidak valid."})
	}
	return response(c, nil, h.service.Acknowledge(c.Context(), uid, input.Awards))
}

func (h *Handler) saveShowcase(c fiber.Ctx) error {
	uid, ok := utils.GetUserID(c)
	if !ok {
		return c.Status(401).JSON(utils.ErrorRes{Error: "Pengguna tidak terautentikasi."})
	}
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
	saved, err := h.service.SaveShowcase(c.Context(), uid, input.Codes)
	if err == nil && !saved {
		return c.Status(422).JSON(utils.ErrorRes{Error: "Pencapaian belum dimiliki."})
	}
	return response(c, input.Codes, err)
}

func (h *Handler) getByCode(c fiber.Ctx) error {
	uid, ok := utils.GetUserID(c)
	if !ok {
		return c.Status(401).JSON(utils.ErrorRes{Error: "Pengguna tidak terautentikasi."})
	}
	items, err := h.service.List(c.Context(), uid)
	if err != nil {
		return response(c, nil, err)
	}
	for _, item := range items {
		if item.Code == c.Params("code") {
			return response(c, item, nil)
		}
	}
	return c.Status(404).JSON(utils.ErrorRes{Error: "Pencapaian tidak ditemukan."})
}

func response(c fiber.Ctx, data any, err error) error {
	if err != nil {
		slog.Error("achievement request", "error", err)
		return c.Status(500).JSON(utils.ErrorRes{Error: "Pencapaian gagal diproses."})
	}
	return c.JSON(fiber.Map{"success": true, "data": data})
}
