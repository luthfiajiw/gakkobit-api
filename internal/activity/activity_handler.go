package activity

import (
	"errors"
	"nihon-no-hikari-api/internal/learningaccess"
	"strconv"
	"strings"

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
	group := app.Group("/api/v1/activity", h.middleware.AuthMiddleware())
	group.Get("/today", h.getToday)
	group.Get("/heatmap", h.getHeatmap)
	group.Get("/learning-progress", h.getLearningProgress)

	practiceGroup := app.Group("/api/v1/practice", h.middleware.AuthMiddleware())
	practiceGroup.Post("/complete", h.completePractice)
}

func getUserID(c fiber.Ctx) (uuid.UUID, error) {
	val := c.Locals(utils.UserIDKey)
	id, ok := val.(uuid.UUID)
	if !ok || id == uuid.Nil {
		return uuid.Nil, errors.New("pengguna tidak terautentikasi")
	}
	return id, nil
}

// getToday godoc
// @Summary Ringkasan aktivitas harian pengguna
// @Description Mengambil ringkasan XP hari ini, target XP harian, streak saat ini, rekor streak, dan status streak freeze sesuai timezone pengguna dengan rollover pukul 04:00 lokal.
// @Tags Activity
// @Produce json
// @Security BearerAuth
// @Success 200 {object} TodayResponse
// @Failure 401 {object} utils.ErrorRes
// @Failure 404 {object} utils.ErrorRes
// @Failure 500 {object} utils.ErrorRes
// @Router /activity/today [get]
func (h *Handler) getToday(c fiber.Ctx) error {
	userID, err := getUserID(c)
	if err != nil {
		return c.Status(fiber.StatusUnauthorized).JSON(utils.ErrorRes{Success: false, Error: err.Error()})
	}

	summary, err := h.service.GetToday(c.Context(), userID)
	if err != nil {
		if errors.Is(err, utils.ErrUserNotFound) {
			return c.Status(fiber.StatusNotFound).JSON(utils.ErrorRes{Success: false, Error: err.Error()})
		}
		return c.Status(fiber.StatusInternalServerError).JSON(utils.ErrorRes{Success: false, Error: "gagal mengambil ringkasan aktivitas hari ini"})
	}

	return c.JSON(TodayResponse{
		Success: true,
		Data:    summary,
	})
}

// getHeatmap godoc
// @Summary Heatmap aktivitas harian pengguna
// @Description Mengambil data heatmap aktivitas dan hari streak freeze dalam rentang N hari terakhir (default 365, rentang 1..365), setelah evaluasi lazy streak/freeze.
// @Tags Activity
// @Produce json
// @Security BearerAuth
// @Param days query int false "Jumlah hari ke belakang (1-365, default 365)" minimum(1) maximum(365) default(365)
// @Success 200 {object} HeatmapResponse
// @Failure 400 {object} utils.ErrorRes
// @Failure 401 {object} utils.ErrorRes
// @Failure 404 {object} utils.ErrorRes
// @Failure 500 {object} utils.ErrorRes
// @Router /activity/heatmap [get]
func (h *Handler) getHeatmap(c fiber.Ctx) error {
	userID, err := getUserID(c)
	if err != nil {
		return c.Status(fiber.StatusUnauthorized).JSON(utils.ErrorRes{Success: false, Error: err.Error()})
	}

	days := DefaultHeatmapDays
	if raw := strings.TrimSpace(c.Query("days")); raw != "" {
		parsed, parseErr := strconv.Atoi(raw)
		if parseErr != nil || parsed < MinHeatmapDays || parsed > MaxHeatmapDays {
			return c.Status(fiber.StatusBadRequest).JSON(utils.ErrorRes{Success: false, Error: ErrInvalidHeatmapDays.Error()})
		}
		days = parsed
	}

	data, err := h.service.GetHeatmap(c.Context(), userID, days)
	if err != nil {
		switch {
		case errors.Is(err, ErrInvalidHeatmapDays):
			return c.Status(fiber.StatusBadRequest).JSON(utils.ErrorRes{Success: false, Error: err.Error()})
		case errors.Is(err, utils.ErrUserNotFound):
			return c.Status(fiber.StatusNotFound).JSON(utils.ErrorRes{Success: false, Error: err.Error()})
		default:
			return c.Status(fiber.StatusInternalServerError).JSON(utils.ErrorRes{Success: false, Error: "gagal mengambil heatmap aktivitas"})
		}
	}

	return c.JSON(HeatmapResponse{
		Success: true,
		Data:    data,
	})
}

// completePractice godoc
// @Summary Catat penyelesaian latihan mandiri
// @Description Mencatat penyelesaian latihan (kanji_practice, grammar_practice, reading_complete, speaking_practice) dengan pemberian tetap 2 XP sekali per item per hari lokal pengguna (rollover 04:00) dan memperbarui streak.
// @Tags Activity
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param request body PracticeCompleteRequest true "Data penyelesaian latihan"
// @Success 200 {object} PracticeCompleteResponse
// @Failure 400 {object} utils.ErrorRes
// @Failure 401 {object} utils.ErrorRes
// @Failure 404 {object} utils.ErrorRes
// @Failure 500 {object} utils.ErrorRes
// @Router /practice/complete [post]
func (h *Handler) completePractice(c fiber.Ctx) error {
	userID, err := getUserID(c)
	if err != nil {
		return c.Status(fiber.StatusUnauthorized).JSON(utils.ErrorRes{Success: false, Error: err.Error()})
	}

	var req PracticeCompleteRequest
	if err := c.Bind().Body(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(utils.ErrorRes{Success: false, Error: "format data tidak valid"})
	}

	if p := learningaccess.From(c.Context()); p != nil {
		kind := map[string]string{KindGrammarPractice: "grammar", KindReadingComplete: "reading", KindKanjiPractice: "kanji"}[req.Kind]
		if !p.Allows(kind, req.ItemID) {
			return learningaccess.Locked(c)
		}
	}
	data, err := h.service.CompletePractice(c.Context(), userID, req)
	if err != nil {
		switch {
		case errors.Is(err, ErrInvalidPracticeInput):
			return c.Status(fiber.StatusBadRequest).JSON(utils.ErrorRes{Success: false, Error: err.Error()})
		case errors.Is(err, utils.ErrUserNotFound):
			return c.Status(fiber.StatusNotFound).JSON(utils.ErrorRes{Success: false, Error: err.Error()})
		default:
			return c.Status(fiber.StatusInternalServerError).JSON(utils.ErrorRes{Success: false, Error: "gagal mencatat penyelesaian latihan"})
		}
	}

	return c.JSON(PracticeCompleteResponse{
		Success: true,
		Data:    data,
	})
}

// getLearningProgress godoc
// @Summary Ringkasan progres belajar lintas modul
// @Description Mengembalikan ringkasan progres pengguna di modul Kotoba, Kanji, Bunpou, Dokkai, Choukai, dan Pelafalan/Shadowing untuk dashboard.
// @Tags Activity
// @Produce json
// @Security BearerAuth
// @Success 200 {object} LearningProgressResponse
// @Failure 401 {object} utils.ErrorRes
// @Failure 404 {object} utils.ErrorRes
// @Failure 500 {object} utils.ErrorRes
// @Router /activity/learning-progress [get]
func (h *Handler) getLearningProgress(c fiber.Ctx) error {
	userID, err := getUserID(c)
	if err != nil {
		return c.Status(fiber.StatusUnauthorized).JSON(utils.ErrorRes{Success: false, Error: err.Error()})
	}

	data, err := h.service.GetLearningProgress(c.Context(), userID)
	if err != nil {
		if errors.Is(err, utils.ErrUserNotFound) {
			return c.Status(fiber.StatusNotFound).JSON(utils.ErrorRes{Success: false, Error: err.Error()})
		}
		return c.Status(fiber.StatusInternalServerError).JSON(utils.ErrorRes{Success: false, Error: "gagal mengambil progres belajar"})
	}

	return c.JSON(LearningProgressResponse{
		Success: true,
		Data:    data,
	})
}
