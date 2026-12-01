package notification

import (
	"errors"
	"strings"

	"nihon-no-hikari-api/pkg/utils"

	"github.com/gofiber/fiber/v3"
)

const unsubscribeSuccessMessage = "Pengingat email harian berhasil dinonaktifkan."

type Handler struct {
	service Service
}

func NewHandler(service Service) *Handler {
	return &Handler{service: service}
}

func (h *Handler) RegisterRoutes(app *fiber.App) {
	group := app.Group("/api/v1/notifications")
	group.Get("/unsubscribe", h.unsubscribeGet)
	group.Post("/unsubscribe", h.unsubscribePost)
}

// unsubscribeGet godoc
// @Summary Berhenti berlangganan pengingat email (GET)
// @Description Endpoint publik untuk menonaktifkan pengingat email harian menggunakan token HMAC bertanda tangan dari tautan email.
// @Tags Notifications
// @Produce json
// @Param token query string true "Token HMAC berhenti berlangganan"
// @Success 200 {object} UnsubscribeResponse
// @Failure 400 {object} utils.ErrorRes
// @Failure 500 {object} utils.ErrorRes
// @Router /notifications/unsubscribe [get]
func (h *Handler) unsubscribeGet(c fiber.Ctx) error {
	return h.handleUnsubscribe(c, strings.TrimSpace(c.Query("token")))
}

// unsubscribePost godoc
// @Summary Berhenti berlangganan pengingat email (POST / RFC 8058 One-Click)
// @Description Endpoint publik untuk menonaktifkan pengingat email harian melalui query parameter ?token=... (RFC 8058) atau body JSON { "token": "..." }.
// @Tags Notifications
// @Accept json
// @Produce json
// @Param token query string false "Token HMAC berhenti berlangganan (RFC 8058)"
// @Param request body UnsubscribeRequest false "Token HMAC dalam body JSON"
// @Success 200 {object} UnsubscribeResponse
// @Failure 400 {object} utils.ErrorRes
// @Failure 500 {object} utils.ErrorRes
// @Router /notifications/unsubscribe [post]
func (h *Handler) unsubscribePost(c fiber.Ctx) error {
	token := strings.TrimSpace(c.Query("token"))
	if token == "" {
		var req UnsubscribeRequest
		if err := c.Bind().Body(&req); err == nil {
			token = strings.TrimSpace(req.Token)
		}
	}
	return h.handleUnsubscribe(c, token)
}

func (h *Handler) handleUnsubscribe(c fiber.Ctx, token string) error {
	if token == "" {
		return c.Status(fiber.StatusBadRequest).JSON(utils.ErrorRes{
			Success: false,
			Error:   ErrInvalidToken.Error(),
		})
	}

	if err := h.service.Unsubscribe(c.Context(), token); err != nil {
		if errors.Is(err, ErrInvalidToken) {
			return c.Status(fiber.StatusBadRequest).JSON(utils.ErrorRes{
				Success: false,
				Error:   ErrInvalidToken.Error(),
			})
		}
		return c.Status(fiber.StatusInternalServerError).JSON(utils.ErrorRes{
			Success: false,
			Error:   "Gagal memproses permintaan berhenti berlangganan.",
		})
	}

	return c.JSON(UnsubscribeResponse{
		Success: true,
		Message: unsubscribeSuccessMessage,
	})
}
