package listening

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
	student := app.Group("/api/v1/listening", h.middleware.AuthMiddleware())
	student.Get("/sets", h.studentListSets)
	student.Get("/sets/:id", h.studentGetSet)
	student.Post("/sets/:id/attempts", h.studentStartAttempt)
	student.Post("/attempts/:attemptId/answer", h.studentAnswerPractice)
	student.Post("/attempts/:attemptId/submit", h.studentSubmitAttempt)
	student.Get("/attempts/:attemptId", h.studentGetAttempt)

	// Static routes registered before parameterized :id routes.
	admin := app.Group("/api/v1/admin/listening", h.middleware.AuthMiddleware(), h.middleware.RequireRole("Admin"))
	admin.Post("/ai/generate", h.generateListening())
	admin.Get("/voices", h.adminListVoices)
	admin.Post("/media", h.adminUploadMedia)
	admin.Get("/sets", h.adminListSets)
	admin.Post("/sets", h.adminCreateSet)
	admin.Get("/sets/:id", h.adminGetSet)
	admin.Put("/sets/:id", h.adminUpdateSet)
	admin.Delete("/sets/:id", h.adminDeleteSet)
	admin.Post("/sets/:id/render-audio", h.adminRenderAudio)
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
	status, message := fiber.StatusInternalServerError, "gagal memproses Choukai"
	var fields FieldErrors
	switch {
	case errors.As(err, &fields):
		status, message = fiber.StatusBadRequest, fields.Error()
	case errors.Is(err, ErrPracticeModeOnly):
		status, message = fiber.StatusBadRequest, err.Error()
	case errors.Is(err, ErrLevelAccessRequired):
		status, message = fiber.StatusForbidden, err.Error()
	case errors.Is(err, ErrSetNotFound), errors.Is(err, ErrItemNotFound), errors.Is(err, ErrAttemptNotFound):
		status, message = fiber.StatusNotFound, err.Error()
	case errors.Is(err, ErrConflict), errors.Is(err, ErrAttemptAlreadySubmitted):
		status, message = fiber.StatusConflict, err.Error()
	case errors.Is(err, ErrTooLarge):
		status, message = fiber.StatusRequestEntityTooLarge, err.Error()
	case errors.Is(err, ErrUpstreamFailure):
		status, message = fiber.StatusBadGateway, ErrUpstreamFailure.Error()
	case errors.Is(err, ErrServiceUnavailable):
		status, message = fiber.StatusServiceUnavailable, ErrServiceUnavailable.Error()
	default:
		slog.Error("listening request failed", "error", err)
	}
	return c.Status(status).JSON(ErrorResponse{Success: false, Error: message, FieldErrors: fields})
}

func parseUUIDParam(c fiber.Ctx, paramName, label string) (uuid.UUID, error) {
	id, err := uuid.Parse(c.Params(paramName))
	if err != nil || id == uuid.Nil {
		return uuid.Nil, FieldErrors{paramName: "UUID " + label + " tidak valid."}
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

func (h *Handler) studentListSets(c fiber.Ctx) error {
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
	f := SetFilter{
		Level:      c.Query("level"),
		Type:       c.Query("type"),
		Search:     search,
		Pagination: pagination,
	}
	items, meta, err := h.service.ListStudentSets(c.Context(), userID, f)
	if err != nil {
		return respondError(c, err)
	}
	return c.JSON(StudentSetsResponse{Success: true, Data: items, Meta: &meta})
}

func (h *Handler) studentGetSet(c fiber.Ctx) error {
	c.Set("Cache-Control", "no-store")
	userID, err := getUserID(c)
	if err != nil {
		return c.Status(fiber.StatusUnauthorized).JSON(ErrorResponse{Success: false, Error: err.Error()})
	}
	setID, err := parseUUIDParam(c, "id", "set choukai")
	if err != nil {
		return respondError(c, err)
	}
	if !learningaccess.From(c.Context()).Allows("listening", setID) {
		return learningaccess.Locked(c)
	}
	ov, err := h.service.GetStudentSetOverview(c.Context(), userID, setID)
	if err != nil {
		return respondError(c, err)
	}
	return c.JSON(StudentSetOverviewResponse{Success: true, Data: ov})
}

func (h *Handler) studentStartAttempt(c fiber.Ctx) error {
	c.Set("Cache-Control", "no-store")
	userID, err := getUserID(c)
	if err != nil {
		return c.Status(fiber.StatusUnauthorized).JSON(ErrorResponse{Success: false, Error: err.Error()})
	}
	setID, err := parseUUIDParam(c, "id", "set choukai")
	if err != nil {
		return respondError(c, err)
	}
	req, err := decodeStrictJSON[StartAttemptRequest](c)
	if err != nil {
		return respondError(c, err)
	}
	if !learningaccess.From(c.Context()).Allows("listening", setID) {
		return learningaccess.Locked(c)
	}
	data, err := h.service.StartAttempt(c.Context(), userID, setID, req)
	if err != nil {
		return respondError(c, err)
	}
	return c.Status(fiber.StatusCreated).JSON(AttemptStartResponse{Success: true, Data: data})
}

func (h *Handler) studentAnswerPractice(c fiber.Ctx) error {
	c.Set("Cache-Control", "no-store")
	userID, err := getUserID(c)
	if err != nil {
		return c.Status(fiber.StatusUnauthorized).JSON(ErrorResponse{Success: false, Error: err.Error()})
	}
	attemptID, err := parseUUIDParam(c, "attemptId", "percobaan choukai")
	if err != nil {
		return respondError(c, err)
	}
	req, err := decodeStrictJSON[AnswerItemRequest](c)
	if err != nil {
		return respondError(c, err)
	}
	data, err := h.service.AnswerPracticeItem(c.Context(), userID, attemptID, req)
	if err != nil {
		return respondError(c, err)
	}
	return c.JSON(PracticeAnswerResponse{Success: true, Data: data})
}

func (h *Handler) studentSubmitAttempt(c fiber.Ctx) error {
	c.Set("Cache-Control", "no-store")
	userID, err := getUserID(c)
	if err != nil {
		return c.Status(fiber.StatusUnauthorized).JSON(ErrorResponse{Success: false, Error: err.Error()})
	}
	attemptID, err := parseUUIDParam(c, "attemptId", "percobaan choukai")
	if err != nil {
		return respondError(c, err)
	}
	req, err := decodeStrictJSON[SubmitAttemptRequest](c)
	if err != nil {
		return respondError(c, err)
	}
	data, err := h.service.SubmitAttempt(c.Context(), userID, attemptID, req)
	if err != nil {
		return respondError(c, err)
	}
	return c.JSON(SubmitAttemptResponse{Success: true, Data: data})
}

func (h *Handler) studentGetAttempt(c fiber.Ctx) error {
	c.Set("Cache-Control", "no-store")
	userID, err := getUserID(c)
	if err != nil {
		return c.Status(fiber.StatusUnauthorized).JSON(ErrorResponse{Success: false, Error: err.Error()})
	}
	attemptID, err := parseUUIDParam(c, "attemptId", "percobaan choukai")
	if err != nil {
		return respondError(c, err)
	}
	data, err := h.service.GetAttemptDetail(c.Context(), userID, attemptID)
	if err != nil {
		return respondError(c, err)
	}
	return c.JSON(AttemptDetailResponse{Success: true, Data: data})
}

func (h *Handler) adminListVoices(c fiber.Ctx) error {
	return c.JSON(VoicesResponse{Success: true, Data: h.service.ListVoices()})
}

func (h *Handler) adminUploadMedia(c fiber.Ctx) error {
	c.Set("Cache-Control", "no-store")
	userID, err := getUserID(c)
	if err != nil {
		return c.Status(fiber.StatusUnauthorized).JSON(ErrorResponse{Success: false, Error: err.Error()})
	}
	form, err := c.MultipartForm()
	if err != nil {
		return respondError(c, FieldErrors{"file": "Kirim satu file gambar melalui multipart/form-data."})
	}
	if len(form.File) != 1 || len(form.File["file"]) != 1 {
		return respondError(c, FieldErrors{"file": "Kirim tepat satu file gambar."})
	}
	file := form.File["file"][0]
	if file.Size > int64(MaxImageBytes) {
		return respondError(c, ErrTooLarge)
	}
	source, err := file.Open()
	if err != nil {
		return respondError(c, FieldErrors{"file": "File tidak dapat dibaca."})
	}
	defer source.Close()

	media, err := h.service.UploadImage(c.Context(), userID, file.Filename, file.Header.Get("Content-Type"), source)
	if err != nil {
		return respondError(c, err)
	}
	return c.Status(fiber.StatusCreated).JSON(MediaResponse{Success: true, Data: media})
}

func (h *Handler) adminListSets(c fiber.Ctx) error {
	c.Set("Cache-Control", "no-store")
	pagination := utils.ParsePaginationParams(c)
	search := c.Query("search")
	if search == "" {
		search = pagination.Search
	}
	f := SetFilter{
		Level:      c.Query("level"),
		Type:       c.Query("type"),
		Status:     c.Query("status"),
		Search:     search,
		Pagination: pagination,
	}
	items, meta, err := h.service.ListAdminSets(c.Context(), f)
	if err != nil {
		return respondError(c, err)
	}
	return c.JSON(AdminSetsResponse{Success: true, Data: items, Meta: &meta})
}

func (h *Handler) adminCreateSet(c fiber.Ctx) error {
	c.Set("Cache-Control", "no-store")
	userID, err := getUserID(c)
	if err != nil {
		return c.Status(fiber.StatusUnauthorized).JSON(ErrorResponse{Success: false, Error: err.Error()})
	}
	in, err := decodeStrictJSON[SetInput](c)
	if err != nil {
		return respondError(c, err)
	}
	created, err := h.service.CreateSet(c.Context(), userID, in)
	if err != nil {
		return respondError(c, err)
	}
	return c.Status(fiber.StatusCreated).JSON(AdminSetDetailResponse{Success: true, Data: created})
}

func (h *Handler) adminGetSet(c fiber.Ctx) error {
	c.Set("Cache-Control", "no-store")
	setID, err := parseUUIDParam(c, "id", "set choukai")
	if err != nil {
		return respondError(c, err)
	}
	detail, err := h.service.GetAdminSetDetail(c.Context(), setID)
	if err != nil {
		return respondError(c, err)
	}
	return c.JSON(AdminSetDetailResponse{Success: true, Data: detail})
}

func (h *Handler) adminUpdateSet(c fiber.Ctx) error {
	c.Set("Cache-Control", "no-store")
	userID, err := getUserID(c)
	if err != nil {
		return c.Status(fiber.StatusUnauthorized).JSON(ErrorResponse{Success: false, Error: err.Error()})
	}
	setID, err := parseUUIDParam(c, "id", "set choukai")
	if err != nil {
		return respondError(c, err)
	}
	in, err := decodeStrictJSON[SetInput](c)
	if err != nil {
		return respondError(c, err)
	}
	updated, err := h.service.UpdateSet(c.Context(), userID, setID, in)
	if err != nil {
		return respondError(c, err)
	}
	return c.JSON(AdminSetDetailResponse{Success: true, Data: updated})
}

func (h *Handler) adminDeleteSet(c fiber.Ctx) error {
	setID, err := parseUUIDParam(c, "id", "set choukai")
	if err != nil {
		return respondError(c, err)
	}
	if err := h.service.DeleteSet(c.Context(), setID); err != nil {
		return respondError(c, err)
	}
	return c.JSON(StatusResponse{Success: true})
}

func (h *Handler) adminRenderAudio(c fiber.Ctx) error {
	c.Set("Cache-Control", "no-store")
	userID, err := getUserID(c)
	if err != nil {
		return c.Status(fiber.StatusUnauthorized).JSON(ErrorResponse{Success: false, Error: err.Error()})
	}
	setID, err := parseUUIDParam(c, "id", "set choukai")
	if err != nil {
		return respondError(c, err)
	}
	data, err := h.service.RenderSetAudio(c.Context(), userID, setID)
	if err != nil {
		return respondError(c, err)
	}
	return c.JSON(RenderAudioResponse{Success: true, Data: data})
}
