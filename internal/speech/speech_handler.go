package speech

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"regexp"
	"strings"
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

type TokenData struct {
	Token     string    `json:"token"`
	Region    string    `json:"region"`
	ExpiresAt time.Time `json:"expires_at"`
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
	key        string
	region     string
	lessons    lessonReader
	middleware middleware.Middleware
	client     *http.Client
	now        func() time.Time
	mu         sync.Mutex
	windows    map[uuid.UUID]requestWindow
	nextPrune  time.Time
}

var regionPattern = regexp.MustCompile(`^[a-z][a-z0-9]{1,40}$`)

func NewHandler(cfg *config.Config, lessons lessonReader, auth middleware.Middleware) *Handler {
	return &Handler{
		key: strings.TrimSpace(cfg.AzureSpeechKey), region: strings.TrimSpace(cfg.AzureSpeechRegion),
		lessons: lessons, middleware: auth, now: time.Now,
		client: &http.Client{
			Timeout:       10 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		windows: make(map[uuid.UUID]requestWindow),
	}
}

func (h *Handler) RegisterRoutes(app *fiber.App) {
	app.Post("/api/v1/lessons/:lessonId/speech-token", h.middleware.AuthMiddleware(), h.issueToken)
	app.Post("/api/v1/speech/token", h.middleware.AuthMiddleware(), h.issueGenericToken)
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
	userID, ok := c.Locals(utils.UserIDKey).(uuid.UUID)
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
	userID, ok := c.Locals(utils.UserIDKey).(uuid.UUID)
	if !ok {
		return failSpeech(c, 401, "user tidak terautentikasi")
	}
	lessonID, err := uuid.Parse(c.Params("lessonId"))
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
	if h.key == "" || !regionPattern.MatchString(h.region) {
		return failSpeech(c, 503, "Fitur baca suara belum dikonfigurasi.")
	}
	// Start the conservative lifetime before exchanging the key, not after network latency.
	issuedAt := h.now()
	req, err := http.NewRequestWithContext(c.Context(), http.MethodPost,
		"https://"+h.region+".api.cognitive.microsoft.com/sts/v1.0/issueToken", nil)
	if err != nil {
		return failSpeech(c, 503, "Konfigurasi layanan suara tidak valid.")
	}
	req.Header.Set("Ocp-Apim-Subscription-Key", h.key)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := h.client.Do(req)
	if err != nil {
		var timeout net.Error
		if errors.Is(err, context.DeadlineExceeded) || errors.As(err, &timeout) && timeout.Timeout() {
			return failSpeech(c, 504, "Layanan suara terlalu lama merespons. Silakan coba lagi.")
		}
		return failSpeech(c, 502, "Gagal terhubung ke layanan suara.")
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return failSpeech(c, 502, "Layanan suara gagal membuat token. Silakan coba lagi.")
	}
	const maxTokenSize = 16 * 1024
	body, err := io.ReadAll(io.LimitReader(res.Body, maxTokenSize+1))
	if err != nil {
		var timeout net.Error
		if errors.Is(err, context.DeadlineExceeded) || errors.As(err, &timeout) && timeout.Timeout() {
			return failSpeech(c, 504, "Layanan suara terlalu lama merespons. Silakan coba lagi.")
		}
		return failSpeech(c, 502, "Respons layanan suara tidak valid.")
	}
	token := strings.TrimSpace(string(body))
	if len(body) > maxTokenSize || token == "" || strings.ContainsAny(token, "\r\n") {
		return failSpeech(c, 502, "Respons layanan suara tidak valid.")
	}
	return c.JSON(TokenResponse{Success: true, Message: "token pembacaan berhasil dibuat", Data: TokenData{
		Token: token, Region: h.region, ExpiresAt: issuedAt.Add(9 * time.Minute),
	}})
}
