package srs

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
	group := app.Group("/api/v1/srs", h.middleware.AuthMiddleware())
	group.Get("/summary", h.getSummary)
	group.Get("/session", h.getSession)
	group.Get("/stats", h.getStats)
	group.Post("/reviews", h.submitReview)
	group.Post("/enrollments", h.enroll)
	group.Get("/topics/:id/status", h.getTopicStatus)
	group.Post("/topics/:id/enroll", h.enrollTopic)
	group.Delete("/topics/:id", h.resetTopic)
}

func getUserID(c fiber.Ctx) (uuid.UUID, error) {
	val := c.Locals(utils.UserIDKey)
	id, ok := val.(uuid.UUID)
	if !ok || id == uuid.Nil {
		return uuid.Nil, errors.New("pengguna tidak terautentikasi")
	}
	return id, nil
}

// getSummary godoc
// @Summary Ringkasan antrean SRS hari ini
// @Description Mengambil jumlah kartu jatuh tempo, kuota kata baru tersisa, topik terdaftar, dan total kartu SRS aktif pengguna.
// @Tags SRS
// @Produce json
// @Security BearerAuth
// @Success 200 {object} SummaryResponse
// @Failure 401 {object} utils.ErrorRes
// @Failure 404 {object} utils.ErrorRes
// @Failure 500 {object} utils.ErrorRes
// @Router /srs/summary [get]
func (h *Handler) getSummary(c fiber.Ctx) error {
	userID, err := getUserID(c)
	if err != nil {
		return c.Status(fiber.StatusUnauthorized).JSON(utils.ErrorRes{Success: false, Error: err.Error()})
	}

	summary, err := h.service.GetSummary(c.Context(), userID)
	if err != nil {
		if errors.Is(err, utils.ErrUserNotFound) {
			return c.Status(fiber.StatusNotFound).JSON(utils.ErrorRes{Success: false, Error: err.Error()})
		}
		return c.Status(fiber.StatusInternalServerError).JSON(utils.ErrorRes{Success: false, Error: "gagal mengambil ringkasan SRS"})
	}

	return c.JSON(SummaryResponse{Success: true, Data: summary})
}

// getSession godoc
// @Summary Ambil batch sesi review SRS
// @Description Mengambil maksimal 50 kartu jatuh tempo ditambah kata baru sesuai sisa batas harian, lengkap dengan preview interval FSRS.
// @Tags SRS
// @Produce json
// @Security BearerAuth
// @Success 200 {object} SessionResponse
// @Failure 401 {object} utils.ErrorRes
// @Failure 404 {object} utils.ErrorRes
// @Failure 500 {object} utils.ErrorRes
// @Router /srs/session [get]
func (h *Handler) getSession(c fiber.Ctx) error {
	userID, err := getUserID(c)
	if err != nil {
		return c.Status(fiber.StatusUnauthorized).JSON(utils.ErrorRes{Success: false, Error: err.Error()})
	}

	session, err := h.service.GetSession(c.Context(), userID)
	if err != nil {
		if errors.Is(err, utils.ErrUserNotFound) {
			return c.Status(fiber.StatusNotFound).JSON(utils.ErrorRes{Success: false, Error: err.Error()})
		}
		return c.Status(fiber.StatusInternalServerError).JSON(utils.ErrorRes{Success: false, Error: "gagal mengambil sesi review SRS"})
	}

	return c.JSON(SessionResponse{Success: true, Data: session})
}

// getStats godoc
// @Summary Statistik penguasaan JLPT dan akurasi review 30 hari
// @Description Mengambil progres penguasaan kosakata aktif per level JLPT (N5-N1, dikuasai jika state=Review dan stability>=21 hari) serta akurasi review 30 hari terakhir.
// @Tags SRS
// @Produce json
// @Security BearerAuth
// @Success 200 {object} StatsResponse
// @Failure 401 {object} utils.ErrorRes
// @Failure 500 {object} utils.ErrorRes
// @Router /srs/stats [get]
func (h *Handler) getStats(c fiber.Ctx) error {
	userID, err := getUserID(c)
	if err != nil {
		return c.Status(fiber.StatusUnauthorized).JSON(utils.ErrorRes{Success: false, Error: err.Error()})
	}

	stats, err := h.service.GetStats(c.Context(), userID)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(utils.ErrorRes{Success: false, Error: "gagal mengambil statistik SRS"})
	}

	return c.JSON(StatsResponse{Success: true, Data: stats})
}

// submitReview godoc
// @Summary Kirim hasil review satu kartu SRS
// @Description Menjadwalkan ulang kartu dengan FSRS (desired retention 0.9), mencatat review log secara idempoten, dan memperbarui XP/streak harian.
// @Tags SRS
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param request body SubmitReviewRequest true "Data rating review kartu"
// @Success 200 {object} SubmitReviewResponse
// @Failure 400 {object} utils.ErrorRes
// @Failure 401 {object} utils.ErrorRes
// @Failure 404 {object} utils.ErrorRes
// @Failure 409 {object} utils.ErrorRes
// @Failure 500 {object} utils.ErrorRes
// @Router /srs/reviews [post]
func (h *Handler) submitReview(c fiber.Ctx) error {
	userID, err := getUserID(c)
	if err != nil {
		return c.Status(fiber.StatusUnauthorized).JSON(utils.ErrorRes{Success: false, Error: err.Error()})
	}

	var req SubmitReviewRequest
	if err := c.Bind().Body(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(utils.ErrorRes{Success: false, Error: "format data tidak valid"})
	}

	if req.Validate() == nil && !learningaccess.From(c.Context()).Allows(string(req.ItemType), req.ItemID) {
		return learningaccess.Locked(c)
	}
	result, err := h.service.SubmitReview(c.Context(), userID, req)
	if err != nil {
		switch {
		case errors.Is(err, ErrInvalidReviewInput), errors.Is(err, ErrInvalidRating):
			return c.Status(fiber.StatusBadRequest).JSON(utils.ErrorRes{Success: false, Error: err.Error()})
		case errors.Is(err, ErrCardNotFound), errors.Is(err, utils.ErrUserNotFound):
			return c.Status(fiber.StatusNotFound).JSON(utils.ErrorRes{Success: false, Error: err.Error()})
		case errors.Is(err, ErrLevelAccessRequired):
			return c.Status(fiber.StatusForbidden).JSON(utils.ErrorRes{Success: false, Error: err.Error()})
		case errors.Is(err, ErrCardSuspended):
			return c.Status(fiber.StatusConflict).JSON(utils.ErrorRes{Success: false, Error: err.Error()})
		default:
			return c.Status(fiber.StatusInternalServerError).JSON(utils.ErrorRes{Success: false, Error: "gagal menyimpan hasil review"})
		}
	}

	return c.JSON(SubmitReviewResponse{Success: true, Data: result})
}

// enroll godoc
// @Summary Daftarkan sumber konten ke SRS secara polimorfik
// @Description Mendaftarkan sumber konten SRS (kotoba_topic, kanji_set, grammar_topic) ke antrean SRS pengguna secara idempoten dengan pemeriksaan akses level.
// @Tags SRS
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param request body EnrollRequest true "Data sumber pendaftaran SRS"
// @Success 200 {object} EnrollmentResponse
// @Failure 400 {object} utils.ErrorRes
// @Failure 401 {object} utils.ErrorRes
// @Failure 403 {object} utils.ErrorRes
// @Failure 404 {object} utils.ErrorRes
// @Failure 501 {object} utils.ErrorRes
// @Failure 500 {object} utils.ErrorRes
// @Router /srs/enrollments [post]
func (h *Handler) enroll(c fiber.Ctx) error {
	userID, err := getUserID(c)
	if err != nil {
		return c.Status(fiber.StatusUnauthorized).JSON(utils.ErrorRes{Success: false, Error: err.Error()})
	}

	var req EnrollRequest
	if err := c.Bind().Body(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(utils.ErrorRes{Success: false, Error: "format data tidak valid"})
	}

	status, err := h.service.Enroll(c.Context(), userID, req)
	if err != nil {
		switch {
		case errors.Is(err, ErrInvalidEnrollmentInput):
			return c.Status(fiber.StatusBadRequest).JSON(utils.ErrorRes{Success: false, Error: err.Error()})
		case errors.Is(err, ErrLevelAccessRequired):
			return c.Status(fiber.StatusForbidden).JSON(utils.ErrorRes{Success: false, Error: err.Error()})
		case errors.Is(err, ErrTopicNotFound), errors.Is(err, ErrSourceNotFound), errors.Is(err, utils.ErrUserNotFound):
			return c.Status(fiber.StatusNotFound).JSON(utils.ErrorRes{Success: false, Error: err.Error()})
		case errors.Is(err, ErrSourceTypeNotSupported):
			return c.Status(fiber.StatusNotImplemented).JSON(utils.ErrorRes{Success: false, Error: err.Error()})
		default:
			return c.Status(fiber.StatusInternalServerError).JSON(utils.ErrorRes{Success: false, Error: "gagal mendaftarkan sumber SRS"})
		}
	}

	return c.JSON(EnrollmentResponse{Success: true, Data: status})
}

// getTopicStatus godoc
// @Summary Status pendaftaran SRS sebuah topik Kotoba
// @Description Mengambil status pendaftaran SRS dan rincian kartu (baru, belajar, review, dikuasai, jatuh tempo) untuk topik tertentu.
// @Tags SRS
// @Produce json
// @Security BearerAuth
// @Param id path string true "UUID topik Kotoba" Format(uuid)
// @Success 200 {object} TopicStatusResponse
// @Failure 400 {object} utils.ErrorRes
// @Failure 401 {object} utils.ErrorRes
// @Failure 404 {object} utils.ErrorRes
// @Failure 500 {object} utils.ErrorRes
// @Router /srs/topics/{id}/status [get]
func (h *Handler) getTopicStatus(c fiber.Ctx) error {
	userID, err := getUserID(c)
	if err != nil {
		return c.Status(fiber.StatusUnauthorized).JSON(utils.ErrorRes{Success: false, Error: err.Error()})
	}

	topicID, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(utils.ErrorRes{Success: false, Error: "ID topik tidak valid"})
	}

	status, err := h.service.GetTopicStatus(c.Context(), userID, topicID)
	if err != nil {
		if errors.Is(err, ErrLevelAccessRequired) {
			return c.Status(fiber.StatusForbidden).JSON(utils.ErrorRes{Success: false, Error: err.Error()})
		}
		if errors.Is(err, ErrTopicNotFound) || errors.Is(err, utils.ErrUserNotFound) {
			return c.Status(fiber.StatusNotFound).JSON(utils.ErrorRes{Success: false, Error: err.Error()})
		}
		return c.Status(fiber.StatusInternalServerError).JSON(utils.ErrorRes{Success: false, Error: "gagal mengambil status SRS topik"})
	}

	return c.JSON(TopicStatusResponse{Success: true, Data: status})
}

// enrollTopic godoc
// @Summary Daftarkan topik Kotoba ke SRS
// @Description Mendaftarkan seluruh kosakata dari topik Kotoba aktif & terlihat ke antrean SRS pengguna secara idempoten.
// @Tags SRS
// @Produce json
// @Security BearerAuth
// @Param id path string true "UUID topik Kotoba" Format(uuid)
// @Success 200 {object} TopicStatusResponse
// @Failure 400 {object} utils.ErrorRes
// @Failure 401 {object} utils.ErrorRes
// @Failure 403 {object} utils.ErrorRes
// @Failure 404 {object} utils.ErrorRes
// @Failure 500 {object} utils.ErrorRes
// @Router /srs/topics/{id}/enroll [post]
func (h *Handler) enrollTopic(c fiber.Ctx) error {
	userID, err := getUserID(c)
	if err != nil {
		return c.Status(fiber.StatusUnauthorized).JSON(utils.ErrorRes{Success: false, Error: err.Error()})
	}

	topicID, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(utils.ErrorRes{Success: false, Error: "ID topik tidak valid"})
	}

	status, err := h.service.EnrollTopic(c.Context(), userID, topicID)
	if err != nil {
		switch {
		case errors.Is(err, ErrLevelAccessRequired):
			return c.Status(fiber.StatusForbidden).JSON(utils.ErrorRes{Success: false, Error: err.Error()})
		case errors.Is(err, ErrTopicNotFound), errors.Is(err, ErrSourceNotFound), errors.Is(err, utils.ErrUserNotFound):
			return c.Status(fiber.StatusNotFound).JSON(utils.ErrorRes{Success: false, Error: err.Error()})
		default:
			return c.Status(fiber.StatusInternalServerError).JSON(utils.ErrorRes{Success: false, Error: "gagal mendaftarkan topik ke SRS"})
		}
	}

	return c.JSON(TopicStatusResponse{Success: true, Data: status})
}

// resetTopic godoc
// @Summary Reset progres SRS sebuah topik Kotoba
// @Description Menghapus seluruh kartu dan pendaftaran SRS pengguna pada topik tertentu tanpa menghapus riwayat log review.
// @Tags SRS
// @Produce json
// @Security BearerAuth
// @Param id path string true "UUID topik Kotoba" Format(uuid)
// @Success 200 {object} utils.SuccessRes
// @Failure 400 {object} utils.ErrorRes
// @Failure 401 {object} utils.ErrorRes
// @Failure 500 {object} utils.ErrorRes
// @Router /srs/topics/{id} [delete]
func (h *Handler) resetTopic(c fiber.Ctx) error {
	userID, err := getUserID(c)
	if err != nil {
		return c.Status(fiber.StatusUnauthorized).JSON(utils.ErrorRes{Success: false, Error: err.Error()})
	}

	topicID, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(utils.ErrorRes{Success: false, Error: "ID topik tidak valid"})
	}

	if err := h.service.ResetTopic(c.Context(), userID, topicID); err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(utils.ErrorRes{Success: false, Error: "gagal mereset progres SRS topik"})
	}

	return c.JSON(utils.SuccessRes{Success: true, Message: "progres SRS topik berhasil direset"})
}
