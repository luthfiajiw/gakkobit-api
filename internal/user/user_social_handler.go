package user

import (
	"errors"
	"log/slog"
	"regexp"
	"strings"

	"github.com/gofiber/fiber/v3"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"nihon-no-hikari-api/pkg/utils"
)

var usernamePattern = regexp.MustCompile(`^[a-z0-9_]{3,30}$`)

func (h *Handler) registerSocialRoutes(app *fiber.App) {
	repo := socialRepository{q: h.pool}
	app.Get("/api/v1/user/social-settings", h.middleware.AuthMiddleware(), func(c fiber.Ctx) error {
		user, err := getUserID(c)
		if err != nil {
			return c.Status(401).JSON(utils.ErrorRes{Error: err.Error()})
		}
		settings, err := repo.settings(c.Context(), user)
		return socialReply(c, settings, err)
	})
	app.Put("/api/v1/user/social-settings", h.middleware.AuthMiddleware(), func(c fiber.Ctx) error {
		user, err := getUserID(c)
		if err != nil {
			return c.Status(401).JSON(utils.ErrorRes{Error: err.Error()})
		}
		var settings socialSettings
		if c.Bind().Body(&settings) != nil {
			return c.Status(400).JSON(utils.ErrorRes{Error: "Pengaturan profil tidak valid."})
		}
		if settings.Username != nil {
			name := strings.ToLower(strings.TrimSpace(*settings.Username))
			if !usernamePattern.MatchString(name) {
				return c.Status(400).JSON(utils.ErrorRes{Error: "Username harus berisi 3–30 huruf Latin, angka, atau garis bawah."})
			}
			settings.Username = &name
		} else if settings.Public {
			return c.Status(400).JSON(utils.ErrorRes{Error: "Isi username untuk membuka profil publik."})
		}
		return socialReply(c, settings, repo.save(c.Context(), user, settings))
	})
	app.Get("/api/v1/profiles/:username", func(c fiber.Ctx) error {
		c.Set("X-Robots-Tag", "noindex")
		profile, err := repo.publicProfile(c.Context(), strings.ToLower(c.Params("username")))
		return socialReply(c, profile, err)
	})
}

func socialReply(c fiber.Ctx, value any, err error) error {
	c.Set("Cache-Control", "no-store")
	if err == nil {
		return c.JSON(fiber.Map{"success": true, "data": value})
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return c.Status(404).JSON(utils.ErrorRes{Error: "Profil tidak ditemukan."})
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		return c.Status(409).JSON(utils.ErrorRes{Error: "Username sudah digunakan."})
	}
	slog.Error("social profile request", "error", err)
	return c.Status(500).JSON(utils.ErrorRes{Error: "Profil gagal diproses."})
}
