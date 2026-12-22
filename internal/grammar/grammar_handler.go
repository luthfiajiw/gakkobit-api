package grammar

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"nihon-no-hikari-api/internal/learningaccess"
	"slices"
	"strings"

	"nihon-no-hikari-api/pkg/ai"
	"nihon-no-hikari-api/pkg/middleware"
	"nihon-no-hikari-api/pkg/utils"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
)

type Handler struct {
	service    Service
	middleware middleware.Middleware
	generator  *ai.Engine
}

func (h *Handler) ConfigureAI(engine *ai.Engine) { h.generator = engine }

func NewHandler(service Service, m middleware.Middleware) *Handler {
	return &Handler{service: service, middleware: m}
}

func (h *Handler) RegisterRoutes(app *fiber.App) {
	student := app.Group("/api/v1/grammar", h.middleware.AuthMiddleware())
	student.Get("/topics", h.studentListTopics)
	student.Get("/topics/:id", h.studentGetTopic)
	student.Get("/points", h.studentListPoints)
	student.Get("/points/:id", h.studentGetPoint)
	student.Post("/points/:id/star-check", h.studentCheckStar)

	admin := app.Group("/api/v1/admin/grammar", h.middleware.AuthMiddleware(), h.middleware.RequireRole("Admin"))
	admin.Post("/ai/generate", h.generateGrammar())
	admin.Get("/topics", h.adminListTopics)
	admin.Post("/topics", h.adminCreateTopic)
	admin.Get("/topics/:id", h.adminGetTopic)
	admin.Put("/topics/:id", h.adminUpdateTopic)
	admin.Delete("/topics/:id", h.adminDeleteTopic)

	admin.Get("/points", h.adminListPoints)
	admin.Post("/points", h.adminCreatePoint)
	admin.Get("/points/:id", h.adminGetPoint)
	admin.Put("/points/:id", h.adminUpdatePoint)
	admin.Delete("/points/:id", h.adminDeletePoint)
}

func getUserID(c fiber.Ctx) (uuid.UUID, error) {
	val := c.Locals(utils.UserIDKey)
	id, ok := val.(uuid.UUID)
	if !ok || id == uuid.Nil {
		return uuid.Nil, errors.New("pengguna tidak terautentikasi")
	}
	return id, nil
}

func respondError(c fiber.Ctx, err error) error {
	status, message := fiber.StatusInternalServerError, "gagal memproses Bunpou"
	var fields FieldErrors
	switch {
	case errors.As(err, &fields):
		status, message = fiber.StatusBadRequest, fields.Error()
	case errors.Is(err, ErrLevelAccessRequired):
		status, message = fiber.StatusForbidden, err.Error()
	case errors.Is(err, ErrTopicNotFound), errors.Is(err, ErrPointNotFound):
		status, message = fiber.StatusNotFound, err.Error()
	case errors.Is(err, ErrConflict):
		status, message = fiber.StatusConflict, err.Error()
	default:
		slog.Error("grammar request failed", "error", err)
	}
	return c.Status(status).JSON(ErrorResponse{Success: false, Error: message, FieldErrors: fields})
}

func parseUUIDParam(c fiber.Ctx, label string) (uuid.UUID, error) {
	id, err := uuid.Parse(c.Params("id"))
	if err != nil || id == uuid.Nil {
		return uuid.Nil, FieldErrors{"id": "UUID " + label + " tidak valid."}
	}
	return id, nil
}

func parseOptionalTopicIDQuery(c fiber.Ctx) (*uuid.UUID, error) {
	raw := strings.TrimSpace(c.Query("topic_id"))
	if raw == "" {
		return nil, nil
	}
	id, err := uuid.Parse(raw)
	if err != nil || id == uuid.Nil {
		return nil, FieldErrors{"topic_id": "UUID topic_id tidak valid."}
	}
	return &id, nil
}

func decodeStrictJSON[T any](c fiber.Ctx) (T, error) {
	var zero T
	if strings.Split(c.Get("Content-Type"), ";")[0] != "application/json" {
		return zero, FieldErrors{"body": "Gunakan application/json."}
	}
	var out *T
	decoder := json.NewDecoder(bytes.NewReader(c.Body()))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&out); err != nil || out == nil {
		return zero, FieldErrors{"body": "Payload JSON tidak valid atau memiliki kolom yang tidak dikenal."}
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return zero, FieldErrors{"body": "Kirim satu objek JSON."}
	}
	return *out, nil
}

// studentListTopics godoc
// @Summary Daftar topik Bunpou siswa
// @Tags Grammar
// @Produce json
// @Security BearerAuth
// @Param level query string false "Level JLPT" Enums(N5,N4,N3,N2,N1)
// @Param search query string false "Cari judul atau deskripsi"
// @Success 200 {object} TopicsResponse
// @Failure 400,401,500 {object} ErrorResponse
// @Router /grammar/topics [get]
func (h *Handler) studentListTopics(c fiber.Ctx) error {
	c.Set("Cache-Control", "no-store")
	userID, err := getUserID(c)
	if err != nil {
		return c.Status(fiber.StatusUnauthorized).JSON(ErrorResponse{Success: false, Error: err.Error()})
	}
	f := TopicFilter{
		Level:  c.Query("level"),
		Search: c.Query("search"),
	}
	topics, err := h.service.ListStudentTopics(c.Context(), userID, f)
	if err != nil {
		return respondError(c, err)
	}
	if p := learningaccess.From(c.Context()); p != nil {
		for i := range topics {
			topics[i].PointCount = p.Count(topics[i].ID)
		}
		topics = slices.DeleteFunc(topics, func(t TopicSummary) bool { return t.PointCount == 0 })
	}
	return c.JSON(TopicsResponse{Success: true, Data: topics})
}

// studentGetTopic godoc
// @Summary Detail topik Bunpou beserta daftar pola tata bahasa
// @Tags Grammar
// @Produce json
// @Security BearerAuth
// @Param id path string true "UUID topik" Format(uuid)
// @Success 200 {object} TopicDetailResponse
// @Failure 400,401,403,404,500 {object} ErrorResponse
// @Router /grammar/topics/{id} [get]
func (h *Handler) studentGetTopic(c fiber.Ctx) error {
	c.Set("Cache-Control", "no-store")
	userID, err := getUserID(c)
	if err != nil {
		return c.Status(fiber.StatusUnauthorized).JSON(ErrorResponse{Success: false, Error: err.Error()})
	}
	id, err := parseUUIDParam(c, "topik")
	if err != nil {
		return respondError(c, err)
	}
	detail, err := h.service.GetStudentTopic(c.Context(), userID, id)
	if err != nil {
		return respondError(c, err)
	}
	detail.Points = learningaccess.Filter(c.Context(), detail.Points, "grammar", func(p PointSummary) uuid.UUID { return p.ID })
	if len(detail.Points) == 0 && learningaccess.From(c.Context()) != nil {
		return learningaccess.Locked(c)
	}
	detail.PointCount = len(detail.Points)
	return c.JSON(TopicDetailResponse{Success: true, Data: detail})
}

// studentListPoints godoc
// @Summary Daftar pola tata bahasa published
// @Tags Grammar
// @Produce json
// @Security BearerAuth
// @Param level query string false "Level JLPT" Enums(N5,N4,N3,N2,N1)
// @Param topic_id query string false "Filter UUID topik" Format(uuid)
// @Param search query string false "Cari pola atau arti"
// @Param page query int false "Nomor halaman"
// @Param limit query int false "Jumlah item per halaman"
// @Success 200 {object} PointsResponse
// @Failure 400,401,500 {object} ErrorResponse
// @Router /grammar/points [get]
func (h *Handler) studentListPoints(c fiber.Ctx) error {
	c.Set("Cache-Control", "no-store")
	topicID, err := parseOptionalTopicIDQuery(c)
	if err != nil {
		return respondError(c, err)
	}
	pagination := utils.ParsePaginationParams(c)
	search := c.Query("search")
	if search == "" {
		search = pagination.Search
	}
	f := PointFilter{
		Level:      c.Query("level"),
		TopicID:    topicID,
		Search:     search,
		Pagination: pagination,
	}
	items, meta, err := h.service.ListStudentPoints(c.Context(), f)
	if err != nil {
		return respondError(c, err)
	}
	return c.JSON(PointsResponse{Success: true, Data: items, Meta: &meta})
}

// studentGetPoint godoc
// @Summary Detail pola tata bahasa siswa
// @Tags Grammar
// @Produce json
// @Security BearerAuth
// @Param id path string true "UUID pola" Format(uuid)
// @Success 200 {object} PointDetailResponse
// @Failure 400,401,403,404,500 {object} ErrorResponse
// @Router /grammar/points/{id} [get]
func (h *Handler) studentGetPoint(c fiber.Ctx) error {
	c.Set("Cache-Control", "no-store")
	userID, err := getUserID(c)
	if err != nil {
		return c.Status(fiber.StatusUnauthorized).JSON(ErrorResponse{Success: false, Error: err.Error()})
	}
	id, err := parseUUIDParam(c, "pola tata bahasa")
	if err != nil {
		return respondError(c, err)
	}
	if !learningaccess.From(c.Context()).Allows("grammar", id) {
		return learningaccess.Locked(c)
	}
	detail, err := h.service.GetStudentPoint(c.Context(), userID, id)
	if err != nil {
		return respondError(c, err)
	}
	detail.RelatedPoints = learningaccess.Filter(c.Context(), detail.RelatedPoints, "grammar", func(p RelatedPointSummary) uuid.UUID { return p.ID })
	return c.JSON(PointDetailResponse{Success: true, Data: detail})
}

func (h *Handler) studentCheckStar(c fiber.Ctx) error {
	c.Set("Cache-Control", "no-store")
	userID, err := getUserID(c)
	if err != nil {
		return c.Status(fiber.StatusUnauthorized).JSON(ErrorResponse{Success: false, Error: err.Error()})
	}
	pointID, err := parseUUIDParam(c, "pola tata bahasa")
	if err != nil {
		return respondError(c, err)
	}
	req, err := decodeStrictJSON[StarCheckRequest](c)
	if err != nil {
		return respondError(c, err)
	}
	if !learningaccess.From(c.Context()).Allows("grammar", pointID) {
		return learningaccess.Locked(c)
	}
	data, err := h.service.CheckStar(c.Context(), userID, pointID, req)
	if err != nil {
		return respondError(c, err)
	}
	return c.JSON(StarCheckResponse{Success: true, Data: data})
}

// adminListTopics godoc
// @Summary Daftar topik Bunpou (admin)
// @Tags Grammar Admin
// @Produce json
// @Security BearerAuth
// @Param level query string false "Level JLPT" Enums(N5,N4,N3,N2,N1)
// @Param status query string false "Status publikasi" Enums(all,draft,published) default(all)
// @Param search query string false "Kata kunci pencarian"
// @Param page query int false "Nomor halaman"
// @Param limit query int false "Jumlah item per halaman"
// @Success 200 {object} AdminTopicsResponse
// @Failure 400,401,403,500 {object} ErrorResponse
// @Router /admin/grammar/topics [get]
func (h *Handler) adminListTopics(c fiber.Ctx) error {
	c.Set("Cache-Control", "no-store")
	pagination := utils.ParsePaginationParams(c)
	search := c.Query("search")
	if search == "" {
		search = pagination.Search
	}
	f := TopicFilter{
		Level:      c.Query("level"),
		Status:     c.Query("status"),
		Search:     search,
		Pagination: pagination,
	}
	items, meta, err := h.service.ListAdminTopics(c.Context(), f)
	if err != nil {
		return respondError(c, err)
	}
	return c.JSON(AdminTopicsResponse{Success: true, Data: items, Meta: &meta})
}

// adminCreateTopic godoc
// @Summary Buat topik Bunpou baru (admin)
// @Tags Grammar Admin
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param body body TopicInput true "Data topik Bunpou"
// @Success 201 {object} AdminTopicResponse
// @Failure 400,401,403,500 {object} ErrorResponse
// @Router /admin/grammar/topics [post]
func (h *Handler) adminCreateTopic(c fiber.Ctx) error {
	c.Set("Cache-Control", "no-store")
	in, err := decodeStrictJSON[TopicInput](c)
	if err != nil {
		return respondError(c, err)
	}
	created, err := h.service.CreateTopic(c.Context(), in)
	if err != nil {
		return respondError(c, err)
	}
	return c.Status(fiber.StatusCreated).JSON(AdminTopicResponse{Success: true, Data: created})
}

// adminGetTopic godoc
// @Summary Detail topik Bunpou (admin)
// @Tags Grammar Admin
// @Produce json
// @Security BearerAuth
// @Param id path string true "UUID topik" Format(uuid)
// @Success 200 {object} AdminTopicResponse
// @Failure 400,401,403,404,500 {object} ErrorResponse
// @Router /admin/grammar/topics/{id} [get]
func (h *Handler) adminGetTopic(c fiber.Ctx) error {
	c.Set("Cache-Control", "no-store")
	id, err := parseUUIDParam(c, "topik")
	if err != nil {
		return respondError(c, err)
	}
	topic, err := h.service.GetAdminTopic(c.Context(), id)
	if err != nil {
		return respondError(c, err)
	}
	return c.JSON(AdminTopicResponse{Success: true, Data: topic})
}

// adminUpdateTopic godoc
// @Summary Perbarui topik Bunpou dengan optimistic locking (admin)
// @Tags Grammar Admin
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param id path string true "UUID topik" Format(uuid)
// @Param body body TopicInput true "Data topik beserta version"
// @Success 200 {object} AdminTopicResponse
// @Failure 400,401,403,404,409,500 {object} ErrorResponse
// @Router /admin/grammar/topics/{id} [put]
func (h *Handler) adminUpdateTopic(c fiber.Ctx) error {
	c.Set("Cache-Control", "no-store")
	id, err := parseUUIDParam(c, "topik")
	if err != nil {
		return respondError(c, err)
	}
	in, err := decodeStrictJSON[TopicInput](c)
	if err != nil {
		return respondError(c, err)
	}
	updated, err := h.service.UpdateTopic(c.Context(), id, in)
	if err != nil {
		return respondError(c, err)
	}
	return c.JSON(AdminTopicResponse{Success: true, Data: updated})
}

// adminDeleteTopic godoc
// @Summary Hapus topik Bunpou beserta seluruh pola dan kartu SRS terkait (admin)
// @Tags Grammar Admin
// @Produce json
// @Security BearerAuth
// @Param id path string true "UUID topik" Format(uuid)
// @Success 200 {object} StatusResponse
// @Failure 400,401,403,404,500 {object} ErrorResponse
// @Router /admin/grammar/topics/{id} [delete]
func (h *Handler) adminDeleteTopic(c fiber.Ctx) error {
	id, err := parseUUIDParam(c, "topik")
	if err != nil {
		return respondError(c, err)
	}
	if err := h.service.DeleteTopic(c.Context(), id); err != nil {
		return respondError(c, err)
	}
	return c.JSON(StatusResponse{Success: true})
}

// adminListPoints godoc
// @Summary Daftar pola Bunpou (admin)
// @Tags Grammar Admin
// @Produce json
// @Security BearerAuth
// @Param level query string false "Level JLPT" Enums(N5,N4,N3,N2,N1)
// @Param topic_id query string false "Filter UUID topik" Format(uuid)
// @Param status query string false "Status publikasi" Enums(all,draft,published) default(all)
// @Param search query string false "Kata kunci pencarian"
// @Param page query int false "Nomor halaman"
// @Param limit query int false "Jumlah item per halaman"
// @Success 200 {object} AdminPointsResponse
// @Failure 400,401,403,500 {object} ErrorResponse
// @Router /admin/grammar/points [get]
func (h *Handler) adminListPoints(c fiber.Ctx) error {
	c.Set("Cache-Control", "no-store")
	topicID, err := parseOptionalTopicIDQuery(c)
	if err != nil {
		return respondError(c, err)
	}
	pagination := utils.ParsePaginationParams(c)
	search := c.Query("search")
	if search == "" {
		search = pagination.Search
	}
	f := PointFilter{
		Level:      c.Query("level"),
		TopicID:    topicID,
		Status:     c.Query("status"),
		Search:     search,
		Pagination: pagination,
	}
	items, meta, err := h.service.ListAdminPoints(c.Context(), f)
	if err != nil {
		return respondError(c, err)
	}
	return c.JSON(AdminPointsResponse{Success: true, Data: items, Meta: &meta})
}

// adminCreatePoint godoc
// @Summary Buat pola Bunpou baru beserta contoh kalimat (admin)
// @Tags Grammar Admin
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param body body PointInput true "Data pola Bunpou"
// @Success 201 {object} AdminPointDetailResponse
// @Failure 400,401,403,500 {object} ErrorResponse
// @Router /admin/grammar/points [post]
func (h *Handler) adminCreatePoint(c fiber.Ctx) error {
	c.Set("Cache-Control", "no-store")
	in, err := decodeStrictJSON[PointInput](c)
	if err != nil {
		return respondError(c, err)
	}
	created, err := h.service.CreatePoint(c.Context(), in)
	if err != nil {
		return respondError(c, err)
	}
	return c.Status(fiber.StatusCreated).JSON(AdminPointDetailResponse{Success: true, Data: created})
}

// adminGetPoint godoc
// @Summary Detail pola Bunpou untuk editor (admin)
// @Tags Grammar Admin
// @Produce json
// @Security BearerAuth
// @Param id path string true "UUID pola" Format(uuid)
// @Success 200 {object} AdminPointDetailResponse
// @Failure 400,401,403,404,500 {object} ErrorResponse
// @Router /admin/grammar/points/{id} [get]
func (h *Handler) adminGetPoint(c fiber.Ctx) error {
	c.Set("Cache-Control", "no-store")
	id, err := parseUUIDParam(c, "pola tata bahasa")
	if err != nil {
		return respondError(c, err)
	}
	detail, err := h.service.GetAdminPoint(c.Context(), id)
	if err != nil {
		return respondError(c, err)
	}
	return c.JSON(AdminPointDetailResponse{Success: true, Data: detail})
}

// adminUpdatePoint godoc
// @Summary Perbarui pola Bunpou dan contoh secara atomik dengan optimistic locking (admin)
// @Tags Grammar Admin
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param id path string true "UUID pola" Format(uuid)
// @Param body body PointInput true "Data pola beserta version"
// @Success 200 {object} AdminPointDetailResponse
// @Failure 400,401,403,404,409,500 {object} ErrorResponse
// @Router /admin/grammar/points/{id} [put]
func (h *Handler) adminUpdatePoint(c fiber.Ctx) error {
	c.Set("Cache-Control", "no-store")
	id, err := parseUUIDParam(c, "pola tata bahasa")
	if err != nil {
		return respondError(c, err)
	}
	in, err := decodeStrictJSON[PointInput](c)
	if err != nil {
		return respondError(c, err)
	}
	updated, err := h.service.UpdatePoint(c.Context(), id, in)
	if err != nil {
		return respondError(c, err)
	}
	return c.JSON(AdminPointDetailResponse{Success: true, Data: updated})
}

// adminDeletePoint godoc
// @Summary Hapus pola Bunpou beserta kartu SRS terkait (admin)
// @Tags Grammar Admin
// @Produce json
// @Security BearerAuth
// @Param id path string true "UUID pola" Format(uuid)
// @Success 200 {object} StatusResponse
// @Failure 400,401,403,404,500 {object} ErrorResponse
// @Router /admin/grammar/points/{id} [delete]
func (h *Handler) adminDeletePoint(c fiber.Ctx) error {
	id, err := parseUUIDParam(c, "pola tata bahasa")
	if err != nil {
		return respondError(c, err)
	}
	if err := h.service.DeletePoint(c.Context(), id); err != nil {
		return respondError(c, err)
	}
	return c.JSON(StatusResponse{Success: true})
}
