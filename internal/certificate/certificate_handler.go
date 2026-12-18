package certificate

import (
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/limiter"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"nihon-no-hikari-api/pkg/middleware"
	"nihon-no-hikari-api/pkg/utils"
)

func (s *Service) RegisterRoutes(app *fiber.App, auth middleware.Middleware) {
	verify := limiter.New(limiter.Config{Max: 30, Expiration: time.Minute})
	app.Get("/api/v1/certificates/verify/:code", verify, func(c fiber.Ctx) error {
		c.Set("Cache-Control", "no-store")
		c.Set("X-Robots-Tag", "noindex, nofollow")
		code := strings.ToUpper(strings.TrimSpace(c.Params("code")))
		if !validCode.MatchString(code) {
			return reply(c, 400, nil, errInvalid)
		}
		result, err := s.repo.verification(c.Context(), code)
		return reply(c, 200, result, err)
	})
	limited := limiter.New(limiter.Config{Max: 10, Expiration: time.Minute,
		KeyGenerator: func(c fiber.Ctx) string { return owner(c).String() },
	})
	group := app.Group("/api/v1/certificates", auth.AuthMiddleware())
	group.Get("", func(c fiber.Ctx) error {
		d, err := s.repo.list(c.Context(), owner(c))
		return reply(c, 200, d, err)
	})
	group.Get("/available", func(c fiber.Ctx) error {
		items, err := s.repo.available(c.Context(), owner(c))
		return reply(c, 200, items, err)
	})
	group.Post("/preview", limited, func(c fiber.Ctx) error {
		var input IssueInput
		if c.Bind().Body(&input) != nil {
			return reply(c, 400, nil, errInvalid)
		}
		data, err := s.preview(c.Context(), owner(c), input)
		if err != nil {
			return reply(c, 200, nil, err)
		}
		return pdfResponse(c, data, "inline")
	})
	group.Post("", limited, func(c fiber.Ctx) error {
		var input IssueInput
		if c.Bind().Body(&input) != nil {
			return reply(c, 400, nil, errInvalid)
		}
		d, err := s.issue(c.Context(), owner(c), input)
		status := 200
		if d.Status == "generating" {
			status = 202
		}
		return reply(c, status, d, err)
	})
	group.Get("/:id", withID(func(c fiber.Ctx, id uuid.UUID) error {
		d, err := s.repo.owned(c.Context(), owner(c), id)
		return reply(c, 200, d, err)
	}))
	group.Get("/:id/download", withID(func(c fiber.Ctx, id uuid.UUID) error {
		data, err := s.download(c.Context(), owner(c), id)
		if err != nil {
			return reply(c, 200, nil, err)
		}
		return pdfResponse(c, data, `attachment; filename="gakkobit-certificate.pdf"`)
	}))
	group.Post("/:id/retry", limited, withID(func(c fiber.Ctx, id uuid.UUID) error {
		if !s.enabled {
			return reply(c, 503, nil, errDisabled)
		}
		d, err := s.repo.retry(c.Context(), owner(c), id)
		return reply(c, 202, d, err)
	}))
	group.Post("/:id/correction-requests", limited, withID(s.requestCorrection))
	app.Get("/api/v1/courses/:id/certificate-eligibility", auth.AuthMiddleware(), withID(func(c fiber.Ctx, id uuid.UUID) error {
		if err := s.repo.refreshCompletion(c.Context(), owner(c), id); err != nil {
			return reply(c, 200, nil, err)
		}
		result, err := s.repo.eligibility(c.Context(), owner(c), id)
		return reply(c, 200, result, err)
	}))
	admin := app.Group("/api/v1/admin/certificates", auth.AuthMiddleware(), auth.RequireRole("Admin"))
	admin.Get("", s.adminList)
	admin.Get("/correction-requests", s.corrections)
	admin.Post("/:id/revoke", withID(s.revoke))
	admin.Post("/:id/reissue", withID(s.reissue))
}

func owner(c fiber.Ctx) uuid.UUID { return c.Locals(utils.UserIDKey).(uuid.UUID) }

func withID(handler func(fiber.Ctx, uuid.UUID) error) fiber.Handler {
	return func(c fiber.Ctx) error {
		id, err := uuid.Parse(c.Params("id"))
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
