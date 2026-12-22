package course

import (
	"encoding/json"
	"errors"
	"log/slog"
	"os"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"nihon-no-hikari-api/internal/course/model"
	"nihon-no-hikari-api/pkg/db"
	"nihon-no-hikari-api/pkg/middleware"
)

func pathError(c fiber.Ctx, code int, msg string) error {
	return c.Status(code).JSON(fiber.Map{"success": false, "error": msg})
}
func pathReply(c fiber.Ctx, data any, err error) error {
	c.Set("Cache-Control", "private, no-store")
	if errors.Is(err, pgx.ErrNoRows) {
		return pathError(c, 404, "Materi tidak tersedia.")
	}
	var pgErr *pgconn.PgError
	if errors.Is(err, invalidMapping) || (errors.As(err, &pgErr) && (pgErr.Code == "23514" || pgErr.Code == "21000" || pgErr.Code == "23505")) {
		return pathError(c, 400, "Periksa judul, durasi, dan item latihan. Pastikan item tersedia, sesuai level, dan tidak ganda.")
	}
	if err != nil {
		slog.Error("learning path", "error", err)
		return pathError(c, 500, "Data pembelajaran belum dapat dimuat.")
	}
	return c.JSON(fiber.Map{"success": true, "data": data})
}

func RegisterActivities(app *fiber.App, q db.Querier, tx db.WithTx, auth middleware.Middleware) {
	if os.Getenv("COURSE_ACTIVITY_EDITOR_ENABLED") == "false" {
		return
	}
	repo := activityRepository{q, tx}
	app.Get("/api/v1/admin/learning-content/coverage", auth.AuthMiddleware(), auth.RequireRole("Admin"), func(c fiber.Ctx) error {
		var course *uuid.UUID
		if value := c.Query("course"); value != "" {
			id, err := uuid.Parse(value)
			if err != nil {
				return pathError(c, 400, "ID kursus tidak valid.")
			}
			course = &id
		}
		report, err := repo.coverage(c.Context(), course, c.Query("kind"))
		return pathReply(c, report, err)
	})
	registerActivityEditor(app.Group("/api/v1/admin/lessons/:parent/activities", auth.AuthMiddleware(), auth.RequireRole("Admin")), repo, false)
	registerActivityEditor(app.Group("/api/v1/admin/modules/:parent/activities", auth.AuthMiddleware(), auth.RequireRole("Admin")), repo, true)
}

func registerActivityEditor(group fiber.Router, repo activityRepository, module bool) {
	handler := func(c fiber.Ctx) error {
		id, err := uuid.Parse(c.Params("parent"))
		if err != nil {
			return pathError(c, 400, "ID materi tidak valid.")
		}
		if c.Method() == "PUT" {
			var list []model.LessonActivity
			if err := c.Bind().Body(&list); err != nil {
				return pathReply(c, nil, invalidMapping)
			}
			if err := repo.save(c.Context(), activityParent{id, module}, list); err != nil {
				return pathReply(c, nil, err)
			}
		}
		data, err := repo.mapping(c.Context(), activityParent{id, module})
		return pathReply(c, json.RawMessage(data), err)
	}
	group.Get("", handler)
	group.Put("", handler)
	group.Get("/search", func(c fiber.Ctx) error {
		id, err := uuid.Parse(c.Params("parent"))
		if err != nil {
			return pathError(c, 400, "ID materi tidak valid.")
		}
		data, err := repo.search(c.Context(), activityParent{id, module}, c.Query("kind"), c.Query("q"), c.Query("package"), max(1, fiber.Query[int](c, "page", 1)), c.Query("unmapped") == "true")
		return pathReply(c, json.RawMessage(data), err)
	})
}
