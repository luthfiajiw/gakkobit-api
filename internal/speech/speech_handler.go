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

type TokenExchanger interface {
	ExchangeToken(ctx context.Context) (TokenData, error)
}

var (
	ErrNotConfigured   = errors.New("fitur suara belum dikonfigurasi")
	ErrUpstreamTimeout = errors.New("layanan suara terlalu lama merespons")
	ErrUpstreamFailure = errors.New("layanan suara gagal membuat token")
)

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

// ExchangeToken exchanges the configured Azure Speech subscription key for a short-lived
// STS authorization token (9-minute conservative client lifetime). It never leaks secrets
// or upstream response bodies and never follows HTTP redirects.
func (h *Handler) ExchangeToken(ctx context.Context) (TokenData, error) {
	if h.key == "" || !regionPattern.MatchString(h.region) {
		return TokenData{}, ErrNotConfigured
	}
	// Start the conservative lifetime before exchanging the key, not after network latency.
	issuedAt := h.now()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		"https://"+h.region+".api.cognitive.microsoft.com/sts/v1.0/issueToken", nil)
	if err != nil {
		return TokenData{}, ErrNotConfigured
	}
	req.Header.Set("Ocp-Apim-Subscription-Key", h.key)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := h.client.Do(req)
	if err != nil {
		var timeout net.Error
		if errors.Is(err, context.DeadlineExceeded) || errors.As(err, &timeout) && timeout.Timeout() {
			return TokenData{}, ErrUpstreamTimeout
		}
		return TokenData{}, ErrUpstreamFailure
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return TokenData{}, ErrUpstreamFailure
	}
	const maxTokenSize = 16 * 1024
	body, err := io.ReadAll(io.LimitReader(res.Body, maxTokenSize+1))
	if err != nil {
		var timeout net.Error
		if errors.Is(err, context.DeadlineExceeded) || errors.As(err, &timeout) && timeout.Timeout() {
			return TokenData{}, ErrUpstreamTimeout
		}
		return TokenData{}, ErrUpstreamFailure
	}
	token := strings.TrimSpace(string(body))
	if len(body) > maxTokenSize || token == "" || strings.ContainsAny(token, "\r\n") {
		return TokenData{}, ErrUpstreamFailure
	}
	return TokenData{
		Token:     token,
		Region:    h.region,
		ExpiresAt: issuedAt.Add(9 * time.Minute),
	}, nil
}

func (h *Handler) exchangeSpeechToken(c fiber.Ctx) error {
	data, err := h.ExchangeToken(c.Context())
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
