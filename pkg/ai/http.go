package ai

import (
	"errors"

	"nihon-no-hikari-api/pkg/utils"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
)

type Response struct {
	Success bool `json:"success"`
	Data    any  `json:"data"`
	Meta    Meta `json:"meta"`
}

type ErrorResponse struct {
	Success bool   `json:"success"`
	Code    string `json:"code"`
	Error   string `json:"error"`
}

func Handler[Request, Result any](available bool, generate func(fiber.Ctx, uuid.UUID, Request) (Result, Meta, error)) fiber.Handler {
	return func(c fiber.Ctx) error {
		c.Set(fiber.HeaderCacheControl, "no-store")
		user, ok := c.Locals(utils.UserIDKey).(uuid.UUID)
		if !ok || user == uuid.Nil {
			return respond(c, 401, "unauthorized", "sesi admin diperlukan")
		}
		if !available {
			return respond(c, 503, "unavailable", ErrUnavailable.Error())
		}
		var request Request
		if len(c.Body()) > 96*1024 || Decode(c.Body(), &request) != nil {
			return respond(c, 400, "invalid_request", "request JSON tidak valid atau terlalu besar")
		}
		result, meta, err := generate(c, user, request)
		if err == nil {
			return c.JSON(Response{Success: true, Data: result, Meta: meta})
		}
		switch {
		case errors.Is(err, ErrRateLimit):
			return respond(c, 429, "quota_exceeded", err.Error())
		case errors.Is(err, ErrUnavailable):
			return respond(c, 503, "unavailable", err.Error())
		case errors.Is(err, ErrProvider):
			return respond(c, 502, "provider_error", err.Error())
		case errors.Is(err, ErrInvalidOutput):
			return respond(c, 502, "invalid_output", err.Error())
		default:
			return respond(c, 400, "invalid_request", err.Error())
		}
	}
}

func respond(c fiber.Ctx, status int, code, message string) error {
	return c.Status(status).JSON(ErrorResponse{Code: code, Error: message})
}
