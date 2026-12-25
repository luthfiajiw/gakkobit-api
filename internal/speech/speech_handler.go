package speech

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"time"

	"nihon-no-hikari-api/config"
	"nihon-no-hikari-api/internal/course/model"
	"nihon-no-hikari-api/pkg/middleware"
	"nihon-no-hikari-api/pkg/utils"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
)

type lessonReader interface {
	GetLessonDetail(context.Context, uuid.UUID) (*model.LessonDetail, error)
}

type TokenResponse struct {
	Success bool      `json:"success"`
	Message string    `json:"message"`
	Data    TokenData `json:"data"`
}

type requestWindow struct {
	start time.Time
	count int
}

type Handler struct {
	service    *Service
	lessons    lessonReader
	middleware middleware.Middleware
	client     *http.Client
	now        func() time.Time
	mu         sync.Mutex
	windows    map[uuid.UUID]requestWindow
	nextPrune  time.Time
}

func NewHandler(cfg *config.Config, lessons lessonReader, auth middleware.Middleware) *Handler {
	return NewHandlerWithService(NewService(cfg), lessons, auth)
}

func NewHandlerWithService(service *Service, lessons lessonReader, auth middleware.Middleware) *Handler {
	h := &Handler{
		service:    service,
		lessons:    lessons,
		middleware: auth,
		client:     service.client,
		now:        time.Now,
		windows:    make(map[uuid.UUID]requestWindow),
	}
	service.now = func() time.Time { return h.now() }
	return h
}

func (h *Handler) RegisterRoutes(app *fiber.App) {
	app.Post("/api/v1/lessons/:lessonId/speech-token", h.middleware.AuthMiddleware(), h.issueToken)
	app.Post("/api/v1/speech/token", h.middleware.AuthMiddleware(), h.issueGenericToken)
}

func (h *Handler) ExchangeToken(ctx context.Context) (TokenData, error) {
	return h.service.ExchangeToken(ctx)
}

func (h *Handler) allow(userID uuid.UUID, now time.Time) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !now.Before(h.nextPrune) {
		for id, window := range h.windows {
			if now.Sub(window.start) >= time.Minute {
				delete(h.windows, id)
			}
		}
		h.nextPrune = now.Add(time.Minute)
	}
	window := h.windows[userID]
	if window.start.IsZero() || now.Sub(window.start) >= time.Minute {
		window = requestWindow{start: now}
	}
	if window.count >= 10 {
		return false
	}
	window.count++
	h.windows[userID] = window
	return true
}

func failSpeech(c fiber.Ctx, status int, message string) error {
	return c.Status(status).JSON(utils.ErrorRes{Success: false, Error: message})
}

// issueGenericToken godoc
// @Summary Token sementara Azure untuk pembacaan teks (TTS)
// @Description Mengembalikan token sementara Azure Speech untuk fitur pembacaan (Kotoba, SRS, dan lainnya) tanpa memerlukan lessonId. Token disimpan di memori klien maksimal sembilan menit; dibatasi 10 permintaan per pengguna per menit (berbagi kuota dengan endpoint speech-token lesson).
// @Tags Speech
// @Produce json
// @Security BearerAuth
// @Success 200 {object} TokenResponse
// @Failure 401 {object} utils.ErrorRes
// @Failure 429 {object} utils.ErrorRes
// @Failure 502 {object} utils.ErrorRes
// @Failure 503 {object} utils.ErrorRes
// @Failure 504 {object} utils.ErrorRes
// @Router /speech/token [post]
func (h *Handler) issueGenericToken(c fiber.Ctx) error {
	c.Set("Cache-Control", "no-store")
	userID, ok := utils.GetUserID(c)
	if !ok {
		return failSpeech(c, 401, "user tidak terautentikasi")
	}
	if !h.allow(userID, h.now()) {
		c.Set("Retry-After", "60")
		return failSpeech(c, 429, "Terlalu banyak permintaan pembacaan. Coba lagi sebentar.")
	}
	return h.exchangeSpeechToken(c)
}

// issueToken godoc
// @Summary Token sementara Azure untuk pembacaan lesson
// @Description Memerlukan lesson terpublikasi. Token disimpan di memori klien maksimal sembilan menit; dibatasi 10 permintaan per pengguna per menit.
// @Tags Lessons
// @Produce json
// @Security BearerAuth
// @Param lessonId path string true "Lesson ID"
// @Success 200 {object} TokenResponse
// @Failure 400 {object} utils.ErrorRes
// @Failure 401 {object} utils.ErrorRes
// @Failure 404 {object} utils.ErrorRes
// @Failure 429 {object} utils.ErrorRes
// @Failure 500 {object} utils.ErrorRes
// @Failure 502 {object} utils.ErrorRes
// @Failure 503 {object} utils.ErrorRes
// @Failure 504 {object} utils.ErrorRes
// @Router /lessons/{lessonId}/speech-token [post]
func (h *Handler) issueToken(c fiber.Ctx) error {
	c.Set("Cache-Control", "no-store")
	userID, ok := utils.GetUserID(c)
	if !ok {
		return failSpeech(c, 401, "user tidak terautentikasi")
	}
	lessonID, err := utils.ParseUUIDParam(c, "lessonId")
	if err != nil {
		return failSpeech(c, 400, "lessonId tidak valid")
	}
	if !h.allow(userID, h.now()) {
		c.Set("Retry-After", "60")
		return failSpeech(c, 429, "Terlalu banyak permintaan pembacaan. Coba lagi sebentar.")
	}
	if _, err := h.lessons.GetLessonDetail(c.Context(), lessonID); err != nil {
		if errors.Is(err, utils.ErrLessonNotFound) {
			return failSpeech(c, 404, "lesson tidak ditemukan")
		}
		return failSpeech(c, 500, "Gagal memeriksa lesson.")
	}
	return h.exchangeSpeechToken(c)
}

func (h *Handler) exchangeSpeechToken(c fiber.Ctx) error {
	data, err := h.service.ExchangeToken(c.Context())
	if err != nil {
		switch {
		case errors.Is(err, ErrNotConfigured):
			return failSpeech(c, 503, "Fitur baca suara belum dikonfigurasi.")
		case errors.Is(err, ErrUpstreamTimeout):
			return failSpeech(c, 504, "Layanan suara terlalu lama merespons. Silakan coba lagi.")
		default:
			return failSpeech(c, 502, "Layanan suara gagal membuat token. Silakan coba lagi.")
		}
	}
	return c.JSON(TokenResponse{Success: true, Message: "token pembacaan berhasil dibuat", Data: data})
}
