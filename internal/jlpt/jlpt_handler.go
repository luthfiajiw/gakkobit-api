package jlpt

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"strings"

	"nihon-no-hikari-api/pkg/ai"
	"nihon-no-hikari-api/pkg/middleware"
	"nihon-no-hikari-api/pkg/utils"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
)

type Handler struct {
	service    Service
	mistakes   MistakesService
	placement  PlacementService
	middleware middleware.Middleware
	generator  *ai.Engine
}

func (h *Handler) ConfigureAI(engine *ai.Engine) { h.generator = engine }

func NewHandler(service Service, m middleware.Middleware) *Handler {
	return &Handler{service: service, middleware: m}
}

func (h *Handler) RegisterRoutes(app *fiber.App) {
	// Student routes
	student := app.Group("/api/v1/jlpt", h.middleware.AuthMiddleware())
	student.Get("/blueprints", h.getBlueprints)
	student.Get("/mock/packages", h.studentListPackages)
	student.Get("/mock/packages/:id", h.studentGetPackage)
	student.Post("/mock/packages/:id/attempts", h.studentStartAttempt)
	student.Get("/mock/attempts/:attemptId", h.studentGetAttempt)
	student.Post("/mock/attempts/:attemptId/sessions/:sessionAttemptId/start", h.studentStartSession)
	student.Put("/mock/attempts/:attemptId/sessions/:sessionAttemptId/answers", h.studentSaveAnswers)
	student.Post("/mock/attempts/:attemptId/sessions/:sessionAttemptId/submit", h.studentSubmitSession)

	// Admin routes (static routes registered before parameterized routes)
	admin := app.Group("/api/v1/admin/jlpt", h.middleware.AuthMiddleware(), h.middleware.RequireRole("Admin"))
	admin.Get("/blueprints", h.getBlueprints)
	admin.Get("/voices", h.adminListVoices)
	admin.Post("/media", h.adminUploadMedia)

	admin.Get("/stimulus-groups", h.adminListStimulusGroups)
	admin.Post("/stimulus-groups", h.adminCreateStimulusGroup)
	admin.Get("/stimulus-groups/:id", h.adminGetStimulusGroup)
	admin.Put("/stimulus-groups/:id", h.adminUpdateStimulusGroup)
	admin.Delete("/stimulus-groups/:id", h.adminDeleteStimulusGroup)
	admin.Post("/stimulus-groups/:id/render-audio", h.adminRenderStimulusGroupAudio)

	admin.Get("/questions", h.adminListQuestions)
	admin.Post("/questions", h.adminCreateQuestion)
	admin.Post("/questions/ai/generate", h.generateQuestions())
	admin.Get("/questions/:id", h.adminGetQuestion)
	admin.Put("/questions/:id", h.adminUpdateQuestion)
	admin.Delete("/questions/:id", h.adminDeleteQuestion)
	admin.Post("/questions/:id/render-audio", h.adminRenderQuestionAudio)

	admin.Get("/packages", h.adminListPackages)
	admin.Post("/packages", h.adminCreatePackage)
	admin.Post("/packages/:id/suggest-questions", h.adminSuggestQuestions)
	admin.Get("/packages/:id", h.adminGetPackage)
	admin.Put("/packages/:id", h.adminUpdatePackage)
	admin.Post("/packages/:id/publish", h.adminPublishPackage)
	admin.Delete("/packages/:id", h.adminDeletePackage)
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
	status, code, message := fiber.StatusInternalServerError, "internal_error", "gagal memproses permintaan JLPT"
	var fields FieldErrors
	switch {
	case errors.As(err, &fields):
		status, code, message = fiber.StatusBadRequest, "validation_error", fields.Error()
	case errors.Is(err, ErrLevelAccessRequired):
		status, code, message = fiber.StatusForbidden, "level_access_required", err.Error()
	case errors.Is(err, ErrNotFound):
		status, code, message = fiber.StatusNotFound, "not_found", err.Error()
	case errors.Is(err, ErrSessionLocked):
		status, code, message = fiber.StatusConflict, "session_locked", err.Error()
	case errors.Is(err, ErrSessionExpired):
		status, code, message = fiber.StatusConflict, "session_expired", err.Error()
	case errors.Is(err, ErrAttemptExpired):
		status, code, message = fiber.StatusConflict, "attempt_expired", err.Error()
	case errors.Is(err, ErrPreviousSessionIncomplete):
		status, code, message = fiber.StatusConflict, "previous_session_incomplete", err.Error()
	case errors.Is(err, ErrPlacementCooldown):
		status, code, message = fiber.StatusConflict, "placement_cooldown", err.Error()
	case errors.Is(err, ErrStageLocked):
		status, code, message = fiber.StatusConflict, "stage_locked", err.Error()
	case errors.Is(err, ErrConflict):
		status, code, message = fiber.StatusConflict, "conflict", err.Error()
	case errors.Is(err, ErrTooLarge):
		status, code, message = fiber.StatusRequestEntityTooLarge, "file_too_large", err.Error()
	case errors.Is(err, ErrUpstreamFailure):
		status, code, message = fiber.StatusBadGateway, "upstream_failure", err.Error()
	case errors.Is(err, ErrServiceUnavailable):
		status, code, message = fiber.StatusServiceUnavailable, "service_unavailable", err.Error()
	default:
		slog.Error("jlpt request failed", "error", err)
	}
	return c.Status(status).JSON(ErrorResponse{
		Success:     false,
		Error:       message,
		Code:        code,
		FieldErrors: fields,
	})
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

func decodeOptionalStrictJSON[T any](c fiber.Ctx) (T, error) {
	var zero T
	if len(bytes.TrimSpace(c.Body())) == 0 {
		return zero, nil
	}
	return decodeStrictJSON[T](c)
}

// --- Shared Reference Handlers ---

func (h *Handler) getBlueprints(c fiber.Ctx) error {
	return c.JSON(Envelope[BlueprintCatalog]{Success: true, Data: h.service.GetBlueprints()})
}

func (h *Handler) adminListVoices(c fiber.Ctx) error {
	return c.JSON(Envelope[any]{Success: true, Data: h.service.ListVoices()})
}

// --- Admin Media ---

func (h *Handler) adminUploadMedia(c fiber.Ctx) error {
	c.Set("Cache-Control", "no-store")
	userID, err := getUserID(c)
	if err != nil {
		return c.Status(fiber.StatusUnauthorized).JSON(ErrorResponse{Success: false, Error: err.Error()})
	}
	form, err := c.MultipartForm()
	if err != nil {
		return respondError(c, FieldErrors{"file": "Kirim satu file melalui multipart/form-data."})
	}
	files := form.File["file"]
	if len(files) != 1 {
		return respondError(c, FieldErrors{"file": "Kirim tepat satu file pada field 'file'."})
	}
	file := files[0]
	kind := c.FormValue("kind")
	if file.Size > int64(MaxAudioBytes) {
		return respondError(c, ErrTooLarge)
	}
	src, err := file.Open()
	if err != nil {
		return respondError(c, FieldErrors{"file": "File tidak dapat dibuka."})
	}
	defer src.Close()

	media, err := h.service.UploadMedia(c.Context(), userID, kind, file.Filename, file.Header.Get("Content-Type"), src)
	if err != nil {
		return respondError(c, err)
	}
	return c.Status(fiber.StatusCreated).JSON(Envelope[Media]{Success: true, Data: media})
}

// --- Admin Stimulus Groups ---

func (h *Handler) adminListStimulusGroups(c fiber.Ctx) error {
	c.Set("Cache-Control", "no-store")
	pag := utils.ParsePaginationParams(c)
	search := c.Query("search")
	if search == "" {
		search = pag.Search
	}
	items, meta, err := h.service.ListStimulusGroups(c.Context(), StimulusGroupFilter{
		Level:      c.Query("level"),
		Section:    c.Query("section"),
		Search:     search,
		Pagination: pag,
	})
	if err != nil {
		return respondError(c, err)
	}
	return c.JSON(Envelope[[]AdminStimulusGroup]{Success: true, Data: items, Meta: &meta})
}

func (h *Handler) adminGetStimulusGroup(c fiber.Ctx) error {
	c.Set("Cache-Control", "no-store")
	id, err := parseUUIDParam(c, "id", "stimulus group")
	if err != nil {
		return respondError(c, err)
	}
	data, err := h.service.GetStimulusGroup(c.Context(), id)
	if err != nil {
		return respondError(c, err)
	}
	return c.JSON(Envelope[AdminStimulusGroup]{Success: true, Data: data})
}

func (h *Handler) adminCreateStimulusGroup(c fiber.Ctx) error {
	c.Set("Cache-Control", "no-store")
	in, err := decodeStrictJSON[StimulusGroupInput](c)
	if err != nil {
		return respondError(c, err)
	}
	data, err := h.service.CreateStimulusGroup(c.Context(), in)
	if err != nil {
		return respondError(c, err)
	}
	return c.Status(fiber.StatusCreated).JSON(Envelope[AdminStimulusGroup]{Success: true, Data: data})
}

func (h *Handler) adminUpdateStimulusGroup(c fiber.Ctx) error {
	c.Set("Cache-Control", "no-store")
	id, err := parseUUIDParam(c, "id", "stimulus group")
	if err != nil {
		return respondError(c, err)
	}
	in, err := decodeStrictJSON[StimulusGroupInput](c)
	if err != nil {
		return respondError(c, err)
	}
	data, err := h.service.UpdateStimulusGroup(c.Context(), id, in)
	if err != nil {
		return respondError(c, err)
	}
	return c.JSON(Envelope[AdminStimulusGroup]{Success: true, Data: data})
}

func (h *Handler) adminDeleteStimulusGroup(c fiber.Ctx) error {
	c.Set("Cache-Control", "no-store")
	id, err := parseUUIDParam(c, "id", "stimulus group")
	if err != nil {
		return respondError(c, err)
	}
	if err := h.service.DeleteStimulusGroup(c.Context(), id); err != nil {
		return respondError(c, err)
	}
	return c.SendStatus(fiber.StatusNoContent)
}

func (h *Handler) adminRenderStimulusGroupAudio(c fiber.Ctx) error {
	c.Set("Cache-Control", "no-store")
	userID, err := getUserID(c)
	if err != nil {
		return c.Status(fiber.StatusUnauthorized).JSON(ErrorResponse{Success: false, Error: err.Error()})
	}
	id, err := parseUUIDParam(c, "id", "stimulus group")
	if err != nil {
		return respondError(c, err)
	}
	res, err := h.service.RenderStimulusGroupAudio(c.Context(), userID, id)
	if err != nil {
		return respondError(c, err)
	}
	return c.JSON(Envelope[RenderAudioResult]{Success: true, Data: res})
}

// --- Admin Questions ---

func (h *Handler) adminListQuestions(c fiber.Ctx) error {
	c.Set("Cache-Control", "no-store")
	pag := utils.ParsePaginationParams(c)
	search := c.Query("search")
	if search == "" {
		search = pag.Search
	}
	items, meta, err := h.service.ListQuestions(c.Context(), QuestionFilter{
		Level:          c.Query("level"),
		Section:        c.Query("section"),
		MondaiType:     c.Query("mondai_type"),
		Usage:          c.Query("usage"),
		UnassignedMock: strings.EqualFold(c.Query("unassigned_mock"), "true"),
		Search:         search,
		Pagination:     pag,
	})
	if err != nil {
		return respondError(c, err)
	}
	return c.JSON(Envelope[[]AdminQuestionSummary]{Success: true, Data: items, Meta: &meta})
}

func (h *Handler) adminGetQuestion(c fiber.Ctx) error {
	c.Set("Cache-Control", "no-store")
	id, err := parseUUIDParam(c, "id", "soal JLPT")
	if err != nil {
		return respondError(c, err)
	}
	data, err := h.service.GetQuestion(c.Context(), id)
	if err != nil {
		return respondError(c, err)
	}
	return c.JSON(Envelope[AdminQuestionDetail]{Success: true, Data: data})
}

func (h *Handler) adminCreateQuestion(c fiber.Ctx) error {
	c.Set("Cache-Control", "no-store")
	in, err := decodeStrictJSON[QuestionInput](c)
	if err != nil {
		return respondError(c, err)
	}
	data, err := h.service.CreateQuestion(c.Context(), in)
	if err != nil {
		return respondError(c, err)
	}
	return c.Status(fiber.StatusCreated).JSON(Envelope[AdminQuestionDetail]{Success: true, Data: data})
}

func (h *Handler) adminUpdateQuestion(c fiber.Ctx) error {
	c.Set("Cache-Control", "no-store")
	id, err := parseUUIDParam(c, "id", "soal JLPT")
	if err != nil {
		return respondError(c, err)
	}
	in, err := decodeStrictJSON[QuestionInput](c)
	if err != nil {
		return respondError(c, err)
	}
	data, err := h.service.UpdateQuestion(c.Context(), id, in)
	if err != nil {
		return respondError(c, err)
	}
	return c.JSON(Envelope[AdminQuestionDetail]{Success: true, Data: data})
}

func (h *Handler) adminDeleteQuestion(c fiber.Ctx) error {
	c.Set("Cache-Control", "no-store")
	id, err := parseUUIDParam(c, "id", "soal JLPT")
	if err != nil {
		return respondError(c, err)
	}
	if err := h.service.DeleteQuestion(c.Context(), id); err != nil {
		return respondError(c, err)
	}
	return c.SendStatus(fiber.StatusNoContent)
}

func (h *Handler) adminRenderQuestionAudio(c fiber.Ctx) error {
	c.Set("Cache-Control", "no-store")
	userID, err := getUserID(c)
	if err != nil {
		return c.Status(fiber.StatusUnauthorized).JSON(ErrorResponse{Success: false, Error: err.Error()})
	}
	id, err := parseUUIDParam(c, "id", "soal JLPT")
	if err != nil {
		return respondError(c, err)
	}
	res, err := h.service.RenderQuestionAudio(c.Context(), userID, id)
	if err != nil {
		return respondError(c, err)
	}
	return c.JSON(Envelope[RenderAudioResult]{Success: true, Data: res})
}

// --- Admin Packages ---

func (h *Handler) adminListPackages(c fiber.Ctx) error {
	c.Set("Cache-Control", "no-store")
	pag := utils.ParsePaginationParams(c)
	search := c.Query("search")
	if search == "" {
		search = pag.Search
	}
	items, meta, err := h.service.ListAdminPackages(c.Context(), PackageFilter{
		Level:      c.Query("level"),
		Search:     search,
		Pagination: pag,
	})
	if err != nil {
		return respondError(c, err)
	}
	return c.JSON(Envelope[[]AdminPackageSummary]{Success: true, Data: items, Meta: &meta})
}

func (h *Handler) adminGetPackage(c fiber.Ctx) error {
	c.Set("Cache-Control", "no-store")
	id, err := parseUUIDParam(c, "id", "paket mock JLPT")
	if err != nil {
		return respondError(c, err)
	}
	data, err := h.service.GetAdminPackage(c.Context(), id)
	if err != nil {
		return respondError(c, err)
	}
	return c.JSON(Envelope[AdminPackageDetail]{Success: true, Data: data})
}

func (h *Handler) adminCreatePackage(c fiber.Ctx) error {
	c.Set("Cache-Control", "no-store")
	in, err := decodeStrictJSON[CreatePackageInput](c)
	if err != nil {
		return respondError(c, err)
	}
	data, err := h.service.CreatePackage(c.Context(), in)
	if err != nil {
		return respondError(c, err)
	}
	return c.Status(fiber.StatusCreated).JSON(Envelope[AdminPackageDetail]{Success: true, Data: data})
}

func (h *Handler) adminUpdatePackage(c fiber.Ctx) error {
	c.Set("Cache-Control", "no-store")
	id, err := parseUUIDParam(c, "id", "paket mock JLPT")
	if err != nil {
		return respondError(c, err)
	}
	in, err := decodeStrictJSON[UpdatePackageInput](c)
	if err != nil {
		return respondError(c, err)
	}
	data, err := h.service.UpdatePackage(c.Context(), id, in)
	if err != nil {
		return respondError(c, err)
	}
	return c.JSON(Envelope[AdminPackageDetail]{Success: true, Data: data})
}

func (h *Handler) adminPublishPackage(c fiber.Ctx) error {
	c.Set("Cache-Control", "no-store")
	id, err := parseUUIDParam(c, "id", "paket mock JLPT")
	if err != nil {
		return respondError(c, err)
	}
	in, err := decodeStrictJSON[PublishPackageInput](c)
	if err != nil {
		return respondError(c, err)
	}
	data, err := h.service.PublishPackage(c.Context(), id, in.IsPublished)
	if err != nil {
		return respondError(c, err)
	}
	return c.JSON(Envelope[AdminPackageDetail]{Success: true, Data: data})
}

func (h *Handler) adminDeletePackage(c fiber.Ctx) error {
	c.Set("Cache-Control", "no-store")
	id, err := parseUUIDParam(c, "id", "paket mock JLPT")
	if err != nil {
		return respondError(c, err)
	}
	if err := h.service.DeletePackage(c.Context(), id); err != nil {
		return respondError(c, err)
	}
	return c.SendStatus(fiber.StatusNoContent)
}

// --- Student Catalog & Exam Runner ---

func (h *Handler) studentListPackages(c fiber.Ctx) error {
	c.Set("Cache-Control", "no-store")
	userID, err := getUserID(c)
	if err != nil {
		return c.Status(fiber.StatusUnauthorized).JSON(ErrorResponse{Success: false, Error: err.Error()})
	}
	pag := utils.ParsePaginationParams(c)
	items, meta, err := h.service.ListStudentPackages(c.Context(), userID, PackageFilter{
		Level:      c.Query("level"),
		Pagination: pag,
	})
	if err != nil {
		return respondError(c, err)
	}
	return c.JSON(Envelope[[]StudentPackageSummary]{Success: true, Data: items, Meta: &meta})
}

func (h *Handler) studentGetPackage(c fiber.Ctx) error {
	c.Set("Cache-Control", "no-store")
	userID, err := getUserID(c)
	if err != nil {
		return c.Status(fiber.StatusUnauthorized).JSON(ErrorResponse{Success: false, Error: err.Error()})
	}
	id, err := parseUUIDParam(c, "id", "paket mock JLPT")
	if err != nil {
		return respondError(c, err)
	}
	data, err := h.service.GetStudentPackageDetail(c.Context(), userID, id)
	if err != nil {
		return respondError(c, err)
	}
	return c.JSON(Envelope[StudentPackageDetail]{Success: true, Data: data})
}

func (h *Handler) studentStartAttempt(c fiber.Ctx) error {
	c.Set("Cache-Control", "no-store")
	userID, err := getUserID(c)
	if err != nil {
		return c.Status(fiber.StatusUnauthorized).JSON(ErrorResponse{Success: false, Error: err.Error()})
	}
	id, err := parseUUIDParam(c, "id", "paket mock JLPT")
	if err != nil {
		return respondError(c, err)
	}
	state, createdNew, err := h.service.StartOrResumeAttempt(c.Context(), userID, id)
	if err != nil {
		return respondError(c, err)
	}
	status := fiber.StatusOK
	if createdNew {
		status = fiber.StatusCreated
	}
	return c.Status(status).JSON(Envelope[AttemptState]{Success: true, Data: state})
}

func (h *Handler) studentStartSession(c fiber.Ctx) error {
	c.Set("Cache-Control", "no-store")
	userID, err := getUserID(c)
	if err != nil {
		return c.Status(fiber.StatusUnauthorized).JSON(ErrorResponse{Success: false, Error: err.Error()})
	}
	attemptID, err := parseUUIDParam(c, "attemptId", "percobaan simulasi")
	if err != nil {
		return respondError(c, err)
	}
	sessionAttemptID, err := parseUUIDParam(c, "sessionAttemptId", "sesi simulasi")
	if err != nil {
		return respondError(c, err)
	}
	data, err := h.service.StartSession(c.Context(), userID, attemptID, sessionAttemptID)
	if err != nil {
		return respondError(c, err)
	}
	return c.JSON(Envelope[ActiveSessionData]{Success: true, Data: data})
}

func (h *Handler) studentSaveAnswers(c fiber.Ctx) error {
	c.Set("Cache-Control", "no-store")
	userID, err := getUserID(c)
	if err != nil {
		return c.Status(fiber.StatusUnauthorized).JSON(ErrorResponse{Success: false, Error: err.Error()})
	}
	attemptID, err := parseUUIDParam(c, "attemptId", "percobaan simulasi")
	if err != nil {
		return respondError(c, err)
	}
	sessionAttemptID, err := parseUUIDParam(c, "sessionAttemptId", "sesi simulasi")
	if err != nil {
		return respondError(c, err)
	}
	req, err := decodeStrictJSON[SaveAnswersRequest](c)
	if err != nil {
		return respondError(c, err)
	}
	data, err := h.service.SaveSessionAnswers(c.Context(), userID, attemptID, sessionAttemptID, req)
	if err != nil {
		return respondError(c, err)
	}
	return c.JSON(Envelope[SaveAnswersResponseData]{Success: true, Data: data})
}

func (h *Handler) studentSubmitSession(c fiber.Ctx) error {
	c.Set("Cache-Control", "no-store")
	userID, err := getUserID(c)
	if err != nil {
		return c.Status(fiber.StatusUnauthorized).JSON(ErrorResponse{Success: false, Error: err.Error()})
	}
	attemptID, err := parseUUIDParam(c, "attemptId", "percobaan simulasi")
	if err != nil {
		return respondError(c, err)
	}
	sessionAttemptID, err := parseUUIDParam(c, "sessionAttemptId", "sesi simulasi")
	if err != nil {
		return respondError(c, err)
	}
	req, err := decodeOptionalStrictJSON[SaveAnswersRequest](c)
	if err != nil {
		return respondError(c, err)
	}
	data, err := h.service.SubmitSession(c.Context(), userID, attemptID, sessionAttemptID, req)
	if err != nil {
		return respondError(c, err)
	}
	return c.JSON(Envelope[SessionSubmitResult]{Success: true, Data: data})
}

func (h *Handler) studentGetAttempt(c fiber.Ctx) error {
	c.Set("Cache-Control", "no-store")
	userID, err := getUserID(c)
	if err != nil {
		return c.Status(fiber.StatusUnauthorized).JSON(ErrorResponse{Success: false, Error: err.Error()})
	}
	attemptID, err := parseUUIDParam(c, "attemptId", "percobaan simulasi")
	if err != nil {
		return respondError(c, err)
	}
	data, err := h.service.GetAttemptDetail(c.Context(), userID, attemptID)
	if err != nil {
		return respondError(c, err)
	}
	return c.JSON(Envelope[AttemptDetailData]{Success: true, Data: data})
}
