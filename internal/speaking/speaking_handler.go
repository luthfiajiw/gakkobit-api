package speaking

import (
	"errors"
	"nihon-no-hikari-api/internal/learningaccess"

	"nihon-no-hikari-api/pkg/middleware"
	"nihon-no-hikari-api/pkg/utils"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
)

type Handler struct {
	service    Service
	middleware middleware.Middleware
}

func NewHandler(service Service, authMiddleware middleware.Middleware) *Handler {
	return &Handler{
		service:    service,
		middleware: authMiddleware,
	}
}

func (h *Handler) RegisterRoutes(app *fiber.App) {
	group := app.Group("/api/v1/speaking", h.middleware.AuthMiddleware())
	group.Get("/quota", h.getQuota)
	group.Post("/assessment-token", h.issueAssessmentToken)
	group.Post("/results", h.recordResult)
	group.Get("/shadowing", h.listShadowing)
}

func getUserID(c fiber.Ctx) (uuid.UUID, error) {
	val := c.Locals(utils.UserIDKey)
	id, ok := val.(uuid.UUID)
	if !ok || id == uuid.Nil {
		return uuid.Nil, errors.New("pengguna tidak terautentikasi")
	}
	return id, nil
}

func writeSpeakingError(c fiber.Ctx, err error, fallback string) error {
	var fe FieldErrors
	if errors.As(err, &fe) {
		return c.Status(fiber.StatusBadRequest).JSON(ErrorResponse{
			Success:     false,
			Error:       fe.Error(),
			FieldErrors: fe,
		})
	}
	switch {
	case errors.Is(err, utils.ErrUserNotFound):
		return c.Status(fiber.StatusNotFound).JSON(ErrorResponse{Success: false, Error: err.Error()})
	case errors.Is(err, ErrLevelAccessRequired):
		return c.Status(fiber.StatusForbidden).JSON(ErrorResponse{Success: false, Error: err.Error()})
	case errors.Is(err, ErrQuotaExceeded):
		return c.Status(fiber.StatusTooManyRequests).JSON(ErrorResponse{Success: false, Error: err.Error()})
	case errors.Is(err, ErrSpeechNotConfigured):
		return c.Status(fiber.StatusServiceUnavailable).JSON(ErrorResponse{Success: false, Error: err.Error()})
	case errors.Is(err, ErrSpeechTimeout):
		return c.Status(fiber.StatusGatewayTimeout).JSON(ErrorResponse{Success: false, Error: err.Error()})
	case errors.Is(err, ErrSpeechUpstream):
		return c.Status(fiber.StatusBadGateway).JSON(ErrorResponse{Success: false, Error: err.Error()})
	default:
		return c.Status(fiber.StatusInternalServerError).JSON(ErrorResponse{Success: false, Error: fallback})
	}
}

// getQuota godoc
// @Summary Kuota latihan pelafalan harian pengguna
// @Description Mengembalikan batas kuota harian, pemakaian hari ini (berdasarkan timezone pengguna dengan rollover 04:00), sisa kuota, dan durasi maksimal rekaman.
// @Tags Speaking
// @Produce json
// @Security BearerAuth
// @Success 200 {object} QuotaResponse
// @Failure 401 {object} ErrorResponse
// @Failure 404 {object} ErrorResponse
// @Failure 500 {object} ErrorResponse
// @Router /speaking/quota [get]
func (h *Handler) getQuota(c fiber.Ctx) error {
	userID, err := getUserID(c)
	if err != nil {
		return c.Status(fiber.StatusUnauthorized).JSON(ErrorResponse{Success: false, Error: err.Error()})
	}
	data, err := h.service.GetQuota(c.Context(), userID)
	if err != nil {
		return writeSpeakingError(c, err, "gagal mengambil kuota pelafalan")
	}
	return c.JSON(QuotaResponse{Success: true, Data: data})
}

// issueAssessmentToken godoc
// @Summary Token sementara Azure untuk penilaian pelafalan
// @Description Mengecek kuota harian pengguna sebelum menukar kunci Azure Speech menjadi token sementara (masa berlaku 9 menit). Mengembalikan 429 jika kuota harian habis.
// @Tags Speaking
// @Produce json
// @Security BearerAuth
// @Success 200 {object} AssessmentTokenResponse
// @Failure 401 {object} ErrorResponse
// @Failure 404 {object} ErrorResponse
// @Failure 429 {object} ErrorResponse
// @Failure 502 {object} ErrorResponse
// @Failure 503 {object} ErrorResponse
// @Failure 504 {object} ErrorResponse
// @Router /speaking/assessment-token [post]
func (h *Handler) issueAssessmentToken(c fiber.Ctx) error {
	c.Set("Cache-Control", "no-store")
	userID, err := getUserID(c)
	if err != nil {
		return c.Status(fiber.StatusUnauthorized).JSON(ErrorResponse{Success: false, Error: err.Error()})
	}
	data, err := h.service.IssueAssessmentToken(c.Context(), userID)
	if err != nil {
		return writeSpeakingError(c, err, "gagal membuat token penilaian pelafalan")
	}
	return c.JSON(AssessmentTokenResponse{Success: true, Data: data})
}

// recordResult godoc
// @Summary Catat hasil penilaian pelafalan
// @Description Menyimpan skor terbaik per item tanpa mengunggah atau menyimpan audio, menambah hitungan kuota harian, dan memberi 2 XP speaking_practice sekali per item per hari lokal.
// @Tags Speaking
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param request body RecordResultRequest true "Hasil penilaian pelafalan"
// @Success 200 {object} RecordResultResponse
// @Failure 400 {object} ErrorResponse
// @Failure 401 {object} ErrorResponse
// @Failure 404 {object} ErrorResponse
// @Failure 429 {object} ErrorResponse
// @Failure 500 {object} ErrorResponse
// @Router /speaking/results [post]
func (h *Handler) recordResult(c fiber.Ctx) error {
	userID, err := getUserID(c)
	if err != nil {
		return c.Status(fiber.StatusUnauthorized).JSON(ErrorResponse{Success: false, Error: err.Error()})
	}
	var req RecordResultRequest
	if err := c.Bind().Body(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(ErrorResponse{Success: false, Error: "format data tidak valid"})
	}
	if !learningaccess.From(c.Context()).Phrase(string(req.SourceType), req.ItemKey) {
		return learningaccess.Locked(c)
	}
	data, err := h.service.RecordResult(c.Context(), userID, req)
	if err != nil {
		return writeSpeakingError(c, err, "gagal mencatat hasil pelafalan")
	}
	return c.JSON(RecordResultResponse{Success: true, Data: data})
}

// listShadowing godoc
// @Summary Daftar kalimat latihan Shadowing lintas modul
// @Description Mengagregasi kalimat terpublikasi dari Kotoba, Bunpou, Dokkai, dan Choukai berdasarkan level JLPT dan sumber, lengkap dengan skor pelafalan terbaik pengguna.
// @Tags Speaking
// @Produce json
// @Security BearerAuth
// @Param level query string false "Filter level JLPT (N5-N1)"
// @Param source query string false "Filter sumber (all|kotoba|grammar|reading|listening)" default(all)
// @Param page query int false "Nomor halaman"
// @Param limit query int false "Jumlah item per halaman"
// @Success 200 {object} ShadowingResponse
// @Failure 400 {object} ErrorResponse
// @Failure 401 {object} ErrorResponse
// @Failure 403 {object} ErrorResponse
// @Failure 500 {object} ErrorResponse
// @Router /speaking/shadowing [get]
func (h *Handler) listShadowing(c fiber.Ctx) error {
	userID, err := getUserID(c)
	if err != nil {
		return c.Status(fiber.StatusUnauthorized).JSON(ErrorResponse{Success: false, Error: err.Error()})
	}
	f := ShadowingFilter{
		Level:      c.Query("level"),
		Source:     c.Query("source"),
		Pagination: utils.ParsePaginationParams(c),
	}
	items, meta, err := h.service.ListShadowingDeck(c.Context(), userID, f)
	if err != nil {
		return writeSpeakingError(c, err, "gagal memuat daftar shadowing")
	}
	return c.JSON(ShadowingResponse{Success: true, Data: items, Meta: &meta})
}
