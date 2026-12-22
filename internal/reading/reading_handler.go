package reading

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"nihon-no-hikari-api/internal/learningaccess"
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
	student := app.Group("/api/v1/readings", h.middleware.AuthMiddleware())
	student.Get("", h.studentList)
	student.Get("/:id", h.studentDetail)
	student.Post("/:id/check", h.studentCheckAnswers)

	// Register static /preview before parameterized /:id.
	admin := app.Group("/api/v1/admin/readings", h.middleware.AuthMiddleware(), h.middleware.RequireRole("Admin"))
	admin.Post("/ai/generate", h.generateReading())
	admin.Post("/preview", h.adminPreview)
	admin.Get("", h.adminList)
	admin.Post("", h.adminCreate)
	admin.Get("/:id", h.adminDetail)
	admin.Put("/:id", h.adminUpdate)
	admin.Delete("/:id", h.adminDelete)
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
	status, message := fiber.StatusInternalServerError, "gagal memproses Dokkai"
	var fields FieldErrors
	switch {
	case errors.As(err, &fields):
		status, message = fiber.StatusBadRequest, fields.Error()
	case errors.Is(err, ErrLevelAccessRequired):
		status, message = fiber.StatusForbidden, err.Error()
	case errors.Is(err, ErrNotFound):
		status, message = fiber.StatusNotFound, err.Error()
	case errors.Is(err, ErrConflict):
		status, message = fiber.StatusConflict, err.Error()
	default:
		slog.Error("reading request failed", "error", err)
	}
	return c.Status(status).JSON(ErrorResponse{Success: false, Error: message, FieldErrors: fields})
}

func parseUUIDParam(c fiber.Ctx) (uuid.UUID, error) {
	id, err := uuid.Parse(c.Params("id"))
	if err != nil || id == uuid.Nil {
		return uuid.Nil, FieldErrors{"id": "UUID bacaan tidak valid."}
	}
	return id, nil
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

// studentList godoc
// @Summary Daftar bacaan Dokkai published
// @Tags Reading
// @Produce json
// @Security BearerAuth
// @Param level query string false "Level JLPT" Enums(N5,N4,N3,N2,N1)
// @Param search query string false "Cari judul atau isi"
// @Param page query int false "Nomor halaman"
// @Param limit query int false "Jumlah item per halaman"
// @Success 200 {object} ReadingsResponse
// @Failure 400,401,500 {object} ErrorResponse
// @Router /readings [get]
func (h *Handler) studentList(c fiber.Ctx) error {
	c.Set("Cache-Control", "no-store")
	userID, err := getUserID(c)
	if err != nil {
		return c.Status(fiber.StatusUnauthorized).JSON(ErrorResponse{Success: false, Error: err.Error()})
	}
	pagination := utils.ParsePaginationParams(c)
	search := c.Query("search")
	if search == "" {
		search = pagination.Search
	}
	f := Filter{
		Level:      c.Query("level"),
		Search:     search,
		Pagination: pagination,
	}
	items, meta, err := h.service.ListStudent(c.Context(), userID, f)
	if err != nil {
		return respondError(c, err)
	}
	return c.JSON(ReadingsResponse{Success: true, Data: items, Meta: &meta})
}

// studentDetail godoc
// @Summary Detail bacaan Dokkai lengkap dengan anotasi, terjemahan, dan soal pemahaman
// @Tags Reading
// @Produce json
// @Security BearerAuth
// @Param id path string true "UUID bacaan" Format(uuid)
// @Success 200 {object} ReadingDetailResponse
// @Failure 400,401,403,404,500 {object} ErrorResponse
// @Router /readings/{id} [get]
func (h *Handler) studentDetail(c fiber.Ctx) error {
	c.Set("Cache-Control", "no-store")
	userID, err := getUserID(c)
	if err != nil {
		return c.Status(fiber.StatusUnauthorized).JSON(ErrorResponse{Success: false, Error: err.Error()})
	}
	id, err := parseUUIDParam(c)
	if err != nil {
		return respondError(c, err)
	}
	if !learningaccess.From(c.Context()).Allows("reading", id) {
		return learningaccess.Locked(c)
	}
	detail, err := h.service.GetStudentDetail(c.Context(), userID, id)
	if err != nil {
		return respondError(c, err)
	}
	return c.JSON(ReadingDetailResponse{Success: true, Data: detail})
}

func (h *Handler) studentCheckAnswers(c fiber.Ctx) error {
	c.Set("Cache-Control", "no-store")
	userID, err := getUserID(c)
	if err != nil {
		return c.Status(fiber.StatusUnauthorized).JSON(ErrorResponse{Success: false, Error: err.Error()})
	}
	id, err := parseUUIDParam(c)
	if err != nil {
		return respondError(c, err)
	}
	req, err := decodeStrictJSON[CheckAnswersRequest](c)
	if err != nil {
		return respondError(c, err)
	}
	if !learningaccess.From(c.Context()).Allows("reading", id) {
		return learningaccess.Locked(c)
	}
	data, err := h.service.CheckAnswers(c.Context(), userID, id, req)
	if err != nil {
		return respondError(c, err)
	}
	return c.JSON(CheckAnswersResponse{Success: true, Data: data})
}

// adminPreview godoc
// @Summary Pratinjau tokenisasi dan anotasi Dokkai tanpa menyimpan (admin)
// @Tags Reading Admin
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param body body PreviewInput true "Teks mentah dan override token opsional"
// @Success 200 {object} PreviewResponse
// @Failure 400,401,403,500 {object} ErrorResponse
// @Router /admin/readings/preview [post]
func (h *Handler) adminPreview(c fiber.Ctx) error {
	c.Set("Cache-Control", "no-store")
	in, err := decodeStrictJSON[PreviewInput](c)
	if err != nil {
		return respondError(c, err)
	}
	data, err := h.service.Preview(c.Context(), in)
	if err != nil {
		return respondError(c, err)
	}
	return c.JSON(PreviewResponse{Success: true, Data: data})
}

// adminList godoc
// @Summary Daftar bacaan Dokkai (admin)
// @Tags Reading Admin
// @Produce json
// @Security BearerAuth
// @Param level query string false "Level JLPT" Enums(N5,N4,N3,N2,N1)
// @Param status query string false "Status publikasi" Enums(all,draft,published) default(all)
// @Param search query string false "Cari judul atau isi"
// @Param page query int false "Nomor halaman"
// @Param limit query int false "Jumlah item per halaman"
// @Success 200 {object} AdminReadingsResponse
// @Failure 400,401,403,500 {object} ErrorResponse
// @Router /admin/readings [get]
func (h *Handler) adminList(c fiber.Ctx) error {
	c.Set("Cache-Control", "no-store")
	pagination := utils.ParsePaginationParams(c)
	search := c.Query("search")
	if search == "" {
		search = pagination.Search
	}
	f := Filter{
		Level:      c.Query("level"),
		Status:     c.Query("status"),
		Search:     search,
		Pagination: pagination,
	}
	items, meta, err := h.service.ListAdmin(c.Context(), f)
	if err != nil {
		return respondError(c, err)
	}
	return c.JSON(AdminReadingsResponse{Success: true, Data: items, Meta: &meta})
}

// adminCreate godoc
// @Summary Buat bacaan Dokkai baru dengan tokenisasi otomatis (admin)
// @Tags Reading Admin
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param body body ReadingInput true "Data bacaan Dokkai"
// @Success 201 {object} AdminReadingDetailResponse
// @Failure 400,401,403,500 {object} ErrorResponse
// @Router /admin/readings [post]
func (h *Handler) adminCreate(c fiber.Ctx) error {
	c.Set("Cache-Control", "no-store")
	in, err := decodeStrictJSON[ReadingInput](c)
	if err != nil {
		return respondError(c, err)
	}
	created, err := h.service.Create(c.Context(), in)
	if err != nil {
		return respondError(c, err)
	}
	return c.Status(fiber.StatusCreated).JSON(AdminReadingDetailResponse{Success: true, Data: created})
}

// adminDetail godoc
// @Summary Detail bacaan Dokkai untuk editor (admin)
// @Tags Reading Admin
// @Produce json
// @Security BearerAuth
// @Param id path string true "UUID bacaan" Format(uuid)
// @Success 200 {object} AdminReadingDetailResponse
// @Failure 400,401,403,404,500 {object} ErrorResponse
// @Router /admin/readings/{id} [get]
func (h *Handler) adminDetail(c fiber.Ctx) error {
	c.Set("Cache-Control", "no-store")
	id, err := parseUUIDParam(c)
	if err != nil {
		return respondError(c, err)
	}
	detail, err := h.service.GetAdminDetail(c.Context(), id)
	if err != nil {
		return respondError(c, err)
	}
	return c.JSON(AdminReadingDetailResponse{Success: true, Data: detail})
}

// adminUpdate godoc
// @Summary Perbarui bacaan Dokkai, anotasi, dan soal dengan optimistic locking (admin)
// @Tags Reading Admin
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param id path string true "UUID bacaan" Format(uuid)
// @Param body body ReadingInput true "Data bacaan beserta version"
// @Success 200 {object} AdminReadingDetailResponse
// @Failure 400,401,403,404,409,500 {object} ErrorResponse
// @Router /admin/readings/{id} [put]
func (h *Handler) adminUpdate(c fiber.Ctx) error {
	c.Set("Cache-Control", "no-store")
	id, err := parseUUIDParam(c)
	if err != nil {
		return respondError(c, err)
	}
	in, err := decodeStrictJSON[ReadingInput](c)
	if err != nil {
		return respondError(c, err)
	}
	updated, err := h.service.Update(c.Context(), id, in)
	if err != nil {
		return respondError(c, err)
	}
	return c.JSON(AdminReadingDetailResponse{Success: true, Data: updated})
}

// adminDelete godoc
// @Summary Hapus bacaan Dokkai beserta soal pemahamannya (admin)
// @Tags Reading Admin
// @Produce json
// @Security BearerAuth
// @Param id path string true "UUID bacaan" Format(uuid)
// @Success 200 {object} StatusResponse
// @Failure 400,401,403,404,500 {object} ErrorResponse
// @Router /admin/readings/{id} [delete]
func (h *Handler) adminDelete(c fiber.Ctx) error {
	id, err := parseUUIDParam(c)
	if err != nil {
		return respondError(c, err)
	}
	if err := h.service.Delete(c.Context(), id); err != nil {
		return respondError(c, err)
	}
	return c.JSON(StatusResponse{Success: true})
}
