package kanji

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"nihon-no-hikari-api/internal/learningaccess"
	"strconv"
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
	// Static routes registered before parameterized :id routes.
	student := app.Group("/api/v1/kanji", h.middleware.AuthMiddleware())
	student.Get("", h.studentList)
	student.Get("/sets", h.studentSets)
	student.Get("/:id", h.studentDetail)

	admin := app.Group("/api/v1/admin/kanji", h.middleware.AuthMiddleware(), h.middleware.RequireRole("Admin"))
	admin.Post("/ai/generate", h.generateKanji())
	admin.Get("/radicals", h.adminRadicals)
	admin.Put("/radicals/:id", h.adminUpdateRadical)
	admin.Get("", h.adminList)
	admin.Get("/:id", h.adminDetail)
	admin.Put("/:id", h.adminUpdate)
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
	status, message := fiber.StatusInternalServerError, "gagal memproses Kanji"
	var fields FieldErrors
	switch {
	case errors.As(err, &fields):
		status, message = fiber.StatusBadRequest, fields.Error()
	case errors.Is(err, ErrLevelAccessRequired):
		status, message = fiber.StatusForbidden, err.Error()
	case errors.Is(err, ErrNotFound), errors.Is(err, ErrRadicalNotFound), errors.Is(err, ErrSetNotFound):
		status, message = fiber.StatusNotFound, err.Error()
	case errors.Is(err, ErrConflict):
		status, message = fiber.StatusConflict, err.Error()
	default:
		slog.Error("kanji request failed", "error", err)
	}
	return c.Status(status).JSON(ErrorResponse{Success: false, Error: message, FieldErrors: fields})
}

func parseUUIDParam(c fiber.Ctx) (uuid.UUID, error) {
	id, err := uuid.Parse(c.Params("id"))
	if err != nil || id == uuid.Nil {
		return uuid.Nil, FieldErrors{"id": "UUID kanji tidak valid."}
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
// @Summary Daftar kanji yang dipublikasikan
// @Description Mengambil daftar kanji berstatus published dengan filter level N5-N1, pencarian (karakter, arti Indonesia, onyomi, kunyomi), dan pagination opsional.
// @Tags Kanji
// @Produce json
// @Security BearerAuth
// @Param level query string false "Level JLPT" Enums(N5,N4,N3,N2,N1)
// @Param search query string false "Kata kunci pencarian"
// @Param page query int false "Nomor halaman"
// @Param limit query int false "Jumlah item per halaman (1-100)"
// @Success 200 {object} KanjiListResponse
// @Failure 400,401,500 {object} ErrorResponse
// @Router /kanji [get]
func (h *Handler) studentList(c fiber.Ctx) error {
	c.Set("Cache-Control", "no-store")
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
	items, meta, err := h.service.ListStudent(c.Context(), f)
	if err != nil {
		return respondError(c, err)
	}
	return c.JSON(KanjiListResponse{Success: true, Data: items, Meta: &meta})
}

// studentSets godoc
// @Summary Daftar set SRS kanji otomatis (20 kanji per set)
// @Description Mengelompokkan kanji published per level menjadi set berisi 20 kanji lengkap dengan pratinjau karakter dan status pendaftaran SRS pengguna.
// @Tags Kanji
// @Produce json
// @Security BearerAuth
// @Param level query string false "Level JLPT" Enums(N5,N4,N3,N2,N1)
// @Success 200 {object} KanjiSetsResponse
// @Failure 400,401,500 {object} ErrorResponse
// @Router /kanji/sets [get]
func (h *Handler) studentSets(c fiber.Ctx) error {
	c.Set("Cache-Control", "no-store")
	userID, err := getUserID(c)
	if err != nil {
		return c.Status(fiber.StatusUnauthorized).JSON(ErrorResponse{Success: false, Error: err.Error()})
	}
	sets, err := h.service.ListSets(c.Context(), userID, c.Query("level"))
	if err != nil {
		return respondError(c, err)
	}
	if learningaccess.From(c.Context()) == nil {
		return c.JSON(KanjiSetsResponse{Success: true, Data: sets})
	}
	visible := sets[:0]
	for _, set := range sets {
		set.KanjiPreview = learningaccess.Filter(c.Context(), set.KanjiPreview, "kanji", func(k KanjiSetPreviewItem) uuid.UUID { return k.ID })
		set.KanjiCount = len(set.KanjiPreview)
		if set.KanjiCount > 0 {
			visible = append(visible, set)
		}
	}
	return c.JSON(KanjiSetsResponse{Success: true, Data: visible})
}

// studentDetail godoc
// @Summary Detail kanji untuk siswa
// @Description Mengambil detail kanji published lengkap dengan radikal, stroke_data, contoh kata Kotoba otomatis, dan contoh manual.
// @Tags Kanji
// @Produce json
// @Security BearerAuth
// @Param id path string true "UUID kanji" Format(uuid)
// @Success 200 {object} KanjiDetailResponse
// @Failure 400,401,403,404,500 {object} ErrorResponse
// @Router /kanji/{id} [get]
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
	if !learningaccess.From(c.Context()).Allows("kanji", id) {
		return learningaccess.Locked(c)
	}
	detail, err := h.service.GetStudentDetail(c.Context(), userID, id)
	if err != nil {
		return respondError(c, err)
	}
	detail.KotobaExamples = learningaccess.Filter(c.Context(), detail.KotobaExamples, "vocabulary", func(k KotobaExample) uuid.UUID { return k.VocabularyID })
	return c.JSON(KanjiDetailResponse{Success: true, Data: detail})
}

// adminList godoc
// @Summary Daftar kanji untuk admin
// @Description Mengambil daftar seluruh kanji (draft dan published) beserta arti Inggris referensi, status publikasi, dan pagination.
// @Tags Kanji Admin
// @Produce json
// @Security BearerAuth
// @Param level query string false "Level JLPT" Enums(N5,N4,N3,N2,N1)
// @Param status query string false "Status publikasi" Enums(all,draft,published) default(all)
// @Param search query string false "Kata kunci pencarian"
// @Param page query int false "Nomor halaman"
// @Param limit query int false "Jumlah item per halaman (1-100)"
// @Success 200 {object} AdminKanjiListResponse
// @Failure 400,401,403,500 {object} ErrorResponse
// @Router /admin/kanji [get]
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
	return c.JSON(AdminKanjiListResponse{Success: true, Data: items, Meta: &meta})
}

// adminDetail godoc
// @Summary Detail kanji untuk editor admin
// @Tags Kanji Admin
// @Produce json
// @Security BearerAuth
// @Param id path string true "UUID kanji" Format(uuid)
// @Success 200 {object} AdminKanjiDetailResponse
// @Failure 400,401,403,404,500 {object} ErrorResponse
// @Router /admin/kanji/{id} [get]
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
	return c.JSON(AdminKanjiDetailResponse{Success: true, Data: detail})
}

// adminUpdate godoc
// @Summary Perbarui data kanji dan contoh manual (admin)
// @Description Memperbarui kanji dengan optimistic locking (version) dan mengganti manual_examples secara atomik. Mempublikasikan kanji mewajibkan meanings_id dan level.
// @Tags Kanji Admin
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param id path string true "UUID kanji" Format(uuid)
// @Param body body UpdateKanjiInput true "Payload editor kanji"
// @Success 200 {object} AdminKanjiDetailResponse
// @Failure 400,401,403,404,409,500 {object} ErrorResponse
// @Router /admin/kanji/{id} [put]
func (h *Handler) adminUpdate(c fiber.Ctx) error {
	c.Set("Cache-Control", "no-store")
	id, err := parseUUIDParam(c)
	if err != nil {
		return respondError(c, err)
	}
	in, err := decodeStrictJSON[UpdateKanjiInput](c)
	if err != nil {
		return respondError(c, err)
	}
	detail, err := h.service.UpdateAdmin(c.Context(), id, in)
	if err != nil {
		return respondError(c, err)
	}
	return c.JSON(AdminKanjiDetailResponse{Success: true, Data: detail})
}

// adminRadicals godoc
// @Summary Daftar 214 radikal Kangxi (admin)
// @Tags Kanji Admin
// @Produce json
// @Security BearerAuth
// @Success 200 {object} RadicalsResponse
// @Failure 401,403,500 {object} ErrorResponse
// @Router /admin/kanji/radicals [get]
func (h *Handler) adminRadicals(c fiber.Ctx) error {
	c.Set("Cache-Control", "no-store")
	radicals, err := h.service.ListRadicals(c.Context())
	if err != nil {
		return respondError(c, err)
	}
	return c.JSON(RadicalsResponse{Success: true, Data: radicals})
}

// adminUpdateRadical godoc
// @Summary Perbarui nama Indonesia radikal Kangxi (admin)
// @Tags Kanji Admin
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param id path int true "Nomor radikal Kangxi (1-214)"
// @Param body body UpdateRadicalInput true "Nama Indonesia radikal"
// @Success 200 {object} RadicalResponse
// @Failure 400,401,403,404,500 {object} ErrorResponse
// @Router /admin/kanji/radicals/{id} [put]
func (h *Handler) adminUpdateRadical(c fiber.Ctx) error {
	c.Set("Cache-Control", "no-store")
	parsed, err := strconv.Atoi(c.Params("id"))
	if err != nil || parsed < 1 || parsed > 214 {
		return respondError(c, FieldErrors{"id": "ID radikal harus bilangan bulat antara 1 sampai 214."})
	}
	in, err := decodeStrictJSON[UpdateRadicalInput](c)
	if err != nil {
		return respondError(c, err)
	}
	radical, err := h.service.UpdateRadical(c.Context(), int16(parsed), in)
	if err != nil {
		return respondError(c, err)
	}
	return c.JSON(RadicalResponse{Success: true, Data: radical})
}
