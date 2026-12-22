package ai

import (
	"context"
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

func Handler[Request, Result any](engine *Engine, feature string, generate func(context.Context, uuid.UUID, Request) (Result, Meta, error)) fiber.Handler {
	if engine != nil && engine.Jobs != nil {
		engine.Jobs.generators[feature] = func(ctx context.Context, user uuid.UUID, input []byte) (Response, error) {
			var request Request
			if err := Decode(input, &request); err != nil {
				return Response{}, err
			}
			result, meta, err := generate(ctx, user, request)
			return Response{Success: err == nil, Data: result, Meta: meta}, err
		}
	}
	return func(c fiber.Ctx) error {
		c.Set(fiber.HeaderCacheControl, "no-store")
		user, ok := c.Locals(utils.UserIDKey).(uuid.UUID)
		if !ok || user == uuid.Nil {
			return respond(c, 401, "unauthorized", "sesi admin diperlukan")
		}
		if engine == nil {
			return respond(c, 503, "unavailable", ErrUnavailable.Error())
		}
		var request Request
		if len(c.Body()) > 96*1024 || Decode(c.Body(), &request) != nil {
			return respond(c, 400, "invalid_request", "request JSON tidak valid atau terlalu besar")
		}
		if c.Query("background") == "1" {
			if engine.Jobs == nil {
				return respond(c, 503, "unavailable", "antrean AI belum tersedia")
			}
			job, err := engine.Jobs.enqueue(c.Context(), user, feature, c.Body())
			if err != nil {
				return respondGenerationError(c, err)
			}
			return c.Status(202).JSON(Response{Success: true, Data: job, Meta: Meta{}})
		}
		result, meta, err := generate(c.Context(), user, request)
		if err == nil {
			return c.JSON(Response{Success: true, Data: result, Meta: meta})
		}
		return respondGenerationError(c, err)
	}
}

func generationError(err error) (int, string) {
	switch {
	case errors.Is(err, ErrRateLimit):
		return 429, "quota_exceeded"
	case errors.Is(err, ErrUnavailable):
		return 503, "unavailable"
	case errors.Is(err, ErrProvider):
		return 502, "provider_error"
	case errors.Is(err, ErrInvalidOutput):
		return 502, "invalid_output"
	default:
		return 400, "invalid_request"
	}
}

func respondGenerationError(c fiber.Ctx, err error) error {
	status, code := generationError(err)
	return respond(c, status, code, err.Error())
}

func respond(c fiber.Ctx, status int, code, message string) error {
	return c.Status(status).JSON(ErrorResponse{Code: code, Error: message})
}
