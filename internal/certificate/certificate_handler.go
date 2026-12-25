package certificate

import (
	"errors"
	"log/slog"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/limiter"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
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
	verify := limiter.New(limiter.Config{Max: 30, Expiration: time.Minute})
	app.Get("/api/v1/certificates/verify/:code", verify, func(c fiber.Ctx) error {
		c.Set("Cache-Control", "no-store")
		c.Set("X-Robots-Tag", "noindex, nofollow")
		result, err := h.service.Verify(c.Context(), c.Params("code"))
		return reply(c, 200, result, err)
	})
	limited := limiter.New(limiter.Config{Max: 10, Expiration: time.Minute,
		KeyGenerator: func(c fiber.Ctx) string { return owner(c).String() },
	})
	group := app.Group("/api/v1/certificates", h.auth.AuthMiddleware())
	group.Get("", func(c fiber.Ctx) error {
		uid, ok := utils.GetUserID(c)
		if !ok {
			return c.Status(401).JSON(utils.ErrorRes{Error: "Pengguna tidak terautentikasi."})
		}
		d, err := h.service.List(c.Context(), uid)
		return reply(c, 200, d, err)
	})
	group.Get("/available", func(c fiber.Ctx) error {
		uid, ok := utils.GetUserID(c)
		if !ok {
			return c.Status(401).JSON(utils.ErrorRes{Error: "Pengguna tidak terautentikasi."})
		}
		items, err := h.service.Available(c.Context(), uid)
		return reply(c, 200, items, err)
	})
	group.Post("/preview", limited, func(c fiber.Ctx) error {
		uid, ok := utils.GetUserID(c)
		if !ok {
			return c.Status(401).JSON(utils.ErrorRes{Error: "Pengguna tidak terautentikasi."})
		}
		var input IssueInput
		if c.Bind().Body(&input) != nil {
			return reply(c, 400, nil, errInvalid)
		}
		data, err := h.service.preview(c.Context(), uid, input)
		if err != nil {
			return reply(c, 200, nil, err)
		}
		return pdfResponse(c, data, "inline")
	})
	group.Post("", limited, func(c fiber.Ctx) error {
		uid, ok := utils.GetUserID(c)
		if !ok {
			return c.Status(401).JSON(utils.ErrorRes{Error: "Pengguna tidak terautentikasi."})
		}
		var input IssueInput
		if c.Bind().Body(&input) != nil {
			return reply(c, 400, nil, errInvalid)
		}
		d, err := h.service.issue(c.Context(), uid, input)
		status := 200
		if d.Status == "generating" {
			status = 202
		}
		return reply(c, status, d, err)
	})
	group.Get("/:id", withID(func(c fiber.Ctx, id uuid.UUID) error {
		uid, ok := utils.GetUserID(c)
		if !ok {
			return c.Status(401).JSON(utils.ErrorRes{Error: "Pengguna tidak terautentikasi."})
		}
		d, err := h.service.GetOwned(c.Context(), uid, id)
		return reply(c, 200, d, err)
	}))
	group.Get("/:id/download", withID(func(c fiber.Ctx, id uuid.UUID) error {
		uid, ok := utils.GetUserID(c)
		if !ok {
			return c.Status(401).JSON(utils.ErrorRes{Error: "Pengguna tidak terautentikasi."})
		}
		data, err := h.service.download(c.Context(), uid, id)
		if err != nil {
			return reply(c, 200, nil, err)
		}
		return pdfResponse(c, data, `attachment; filename="gakkobit-certificate.pdf"`)
	}))
	group.Post("/:id/retry", limited, withID(func(c fiber.Ctx, id uuid.UUID) error {
		uid, ok := utils.GetUserID(c)
		if !ok {
			return c.Status(401).JSON(utils.ErrorRes{Error: "Pengguna tidak terautentikasi."})
		}
		d, err := h.service.Retry(c.Context(), uid, id)
		return reply(c, 202, d, err)
	}))
	group.Post("/:id/correction-requests", limited, withID(h.requestCorrection))
	app.Get("/api/v1/courses/:id/certificate-eligibility", h.auth.AuthMiddleware(), withID(func(c fiber.Ctx, id uuid.UUID) error {
		uid, ok := utils.GetUserID(c)
		if !ok {
			return c.Status(401).JSON(utils.ErrorRes{Error: "Pengguna tidak terautentikasi."})
		}
		result, err := h.service.GetEligibility(c.Context(), uid, id)
		return reply(c, 200, result, err)
	}))
	admin := app.Group("/api/v1/admin/certificates", h.auth.AuthMiddleware(), h.auth.RequireRole("Admin"))
	admin.Get("", h.adminList)
	admin.Get("/correction-requests", h.corrections)
	admin.Post("/:id/revoke", withID(h.revoke))
	admin.Post("/:id/reissue", withID(h.reissue))
}

func (h *Handler) requestCorrection(c fiber.Ctx, id uuid.UUID) error {
	uid, ok := utils.GetUserID(c)
	if !ok {
		return c.Status(401).JSON(utils.ErrorRes{Error: "Pengguna tidak terautentikasi."})
	}
	var input struct {
		Recipient string `json:"recipient_name"`
	}
	if c.Bind().Body(&input) != nil {
		return reply(c, 400, nil, errInvalid)
	}
	request, err := h.service.RequestCorrection(c.Context(), uid, id, input.Recipient)
	return reply(c, 201, request, err)
}

func (h *Handler) adminList(c fiber.Ctx) error {
	items, total, err := h.service.AdminList(c.Context(), utils.ParsePaginationParams(c))
	return reply(c, 200, fiber.Map{"items": items, "total": total}, err)
}

func (h *Handler) corrections(c fiber.Ctx) error {
	items, err := h.service.Corrections(c.Context(), utils.ParsePaginationParams(c))
	return reply(c, 200, items, err)
}

func (h *Handler) revoke(c fiber.Ctx, id uuid.UUID) error {
	adminID, ok := utils.GetUserID(c)
	if !ok {
		return c.Status(401).JSON(utils.ErrorRes{Error: "Pengguna tidak terautentikasi."})
	}
	var input struct {
		Reason string `json:"reason"`
	}
	if c.Bind().Body(&input) != nil {
		return reply(c, 400, nil, errInvalid)
	}
	err := h.service.Revoke(c.Context(), adminID, id, input.Reason)
	return reply(c, 200, nil, err)
}

func (h *Handler) reissue(c fiber.Ctx, id uuid.UUID) error {
	adminID, ok := utils.GetUserID(c)
	if !ok {
		return c.Status(401).JSON(utils.ErrorRes{Error: "Pengguna tidak terautentikasi."})
	}
	var input struct {
		Reason string `json:"reason"`
	}
	if c.Bind().Body(&input) != nil {
		return reply(c, 400, nil, errInvalid)
	}
	result, err := h.service.Reissue(c.Context(), adminID, id, input.Reason)
	return reply(c, 202, result, err)
}

func owner(c fiber.Ctx) uuid.UUID {
	id, _ := utils.GetUserID(c)
	return id
}

func withID(handler func(fiber.Ctx, uuid.UUID) error) fiber.Handler {
	return func(c fiber.Ctx) error {
		id, err := utils.ParseUUIDParam(c, "id")
		if err != nil {
			return reply(c, 400, nil, errInvalid)
		}
		return handler(c, id)
	}
}

func pdfResponse(c fiber.Ctx, data []byte, disposition string) error {
	c.Set("Cache-Control", "private, no-store")
	c.Set("Content-Type", "application/pdf")
	c.Set("Content-Disposition", disposition)
	return c.Send(data)
}

func reply(c fiber.Ctx, status int, data any, err error) error {
	c.Set("Cache-Control", "no-store")
	if err == nil {
		return c.Status(status).JSON(fiber.Map{"success": true, "data": data})
	}
	message := "Sertifikat gagal diproses."
	switch {
	case errors.Is(err, errInvalid):
		status, message = 400, err.Error()
	case errors.Is(err, errLocked):
		status, message = 422, err.Error()
	case errors.Is(err, errConflict):
		status, message = 409, err.Error()
	case errors.Is(err, errDisabled):
		status, message = 503, err.Error()
	case errors.Is(err, pgx.ErrNoRows):
		status, message = 404, "Sertifikat atau kursus tidak ditemukan."
	default:
		status = 500
		slog.Error("certificate request", "error", err)
	}
	return c.Status(status).JSON(utils.ErrorRes{Error: message})
}
