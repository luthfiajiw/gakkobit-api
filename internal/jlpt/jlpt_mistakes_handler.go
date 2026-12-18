package jlpt

import (
	"strconv"

	"nihon-no-hikari-api/pkg/utils"

	"github.com/gofiber/fiber/v3"
)

func (h *Handler) RegisterMistakeRoutes(app *fiber.App, ms MistakesService) {
	h.mistakes = ms
	if ms == nil {
		return
	}
	student := app.Group("/api/v1/jlpt", h.middleware.AuthMiddleware())
	// Static /mistakes/review MUST be registered before /mistakes/:id
	student.Get("/mistakes/review", h.studentGetMistakeReview)
	student.Get("/mistakes", h.studentListMistakes)
	student.Post("/mistakes/:id/archive", h.studentArchiveMistake)
	student.Post("/mistakes/:id/unarchive", h.studentUnarchiveMistake)
	student.Post("/mistakes/:id/review", h.studentSubmitMistakeReview)
	student.Get("/analysis", h.studentGetWeaknessAnalysis)
}

func (h *Handler) studentListMistakes(c fiber.Ctx) error {
	c.Set("Cache-Control", "no-store")
	userID, err := getUserID(c)
	if err != nil {
		return c.Status(fiber.StatusUnauthorized).JSON(ErrorResponse{Success: false, Error: err.Error()})
	}
	pag := utils.ParsePaginationParams(c)
	data, meta, err := h.mistakes.ListMistakes(c.Context(), userID, MistakeFilter{
		Status:     c.Query("status"),
		SourceType: c.Query("source_type"),
		Level:      c.Query("level"),
		Section:    c.Query("section"),
		MondaiType: c.Query("mondai_type"),
		Pagination: pag,
	})
	if err != nil {
		return respondError(c, err)
	}
	return c.JSON(Envelope[MistakeListData]{Success: true, Data: data, Meta: &meta})
}

func (h *Handler) studentArchiveMistake(c fiber.Ctx) error {
	c.Set("Cache-Control", "no-store")
	userID, err := getUserID(c)
	if err != nil {
		return c.Status(fiber.StatusUnauthorized).JSON(ErrorResponse{Success: false, Error: err.Error()})
	}
	id, err := parseUUIDParam(c, "id", "soal salah")
	if err != nil {
		return respondError(c, err)
	}
	item, err := h.mistakes.ArchiveMistake(c.Context(), userID, id)
	if err != nil {
		return respondError(c, err)
	}
	return c.JSON(Envelope[MistakeListItem]{Success: true, Data: item})
}

func (h *Handler) studentUnarchiveMistake(c fiber.Ctx) error {
	c.Set("Cache-Control", "no-store")
	userID, err := getUserID(c)
	if err != nil {
		return c.Status(fiber.StatusUnauthorized).JSON(ErrorResponse{Success: false, Error: err.Error()})
	}
	id, err := parseUUIDParam(c, "id", "soal salah")
	if err != nil {
		return respondError(c, err)
	}
	item, err := h.mistakes.UnarchiveMistake(c.Context(), userID, id)
	if err != nil {
		return respondError(c, err)
	}
	return c.JSON(Envelope[MistakeListItem]{Success: true, Data: item})
}

func (h *Handler) studentGetMistakeReview(c fiber.Ctx) error {
	c.Set("Cache-Control", "private, no-store")
	userID, err := getUserID(c)
	if err != nil {
		return c.Status(fiber.StatusUnauthorized).JSON(ErrorResponse{Success: false, Error: err.Error()})
	}
	limit := DefaultMistakeReviewLimit
	if raw := c.Query("limit"); raw != "" {
		if parsed, err := strconv.Atoi(raw); err == nil {
			limit = parsed
		}
	}
	data, err := h.mistakes.GetReviewSession(c.Context(), userID, MistakeFilter{
		SourceType: c.Query("source_type"),
		Level:      c.Query("level"),
		Section:    c.Query("section"),
		MondaiType: c.Query("mondai_type"),
	}, limit)
	if err != nil {
		return respondError(c, err)
	}
	return c.JSON(Envelope[MistakeReviewSessionData]{Success: true, Data: data})
}

func (h *Handler) studentSubmitMistakeReview(c fiber.Ctx) error {
	c.Set("Cache-Control", "no-store")
	userID, err := getUserID(c)
	if err != nil {
		return c.Status(fiber.StatusUnauthorized).JSON(ErrorResponse{Success: false, Error: err.Error()})
	}
	id, err := parseUUIDParam(c, "id", "soal salah")
	if err != nil {
		return respondError(c, err)
	}
	req, err := decodeStrictJSON[SubmitMistakeReviewRequest](c)
	if err != nil {
		return respondError(c, err)
	}
	data, err := h.mistakes.SubmitReviewAnswer(c.Context(), userID, id, req)
	if err != nil {
		return respondError(c, err)
	}
	return c.JSON(Envelope[SubmitMistakeReviewData]{Success: true, Data: data})
}

func (h *Handler) studentGetWeaknessAnalysis(c fiber.Ctx) error {
	c.Set("Cache-Control", "no-store")
	userID, err := getUserID(c)
	if err != nil {
		return c.Status(fiber.StatusUnauthorized).JSON(ErrorResponse{Success: false, Error: err.Error()})
	}
	data, err := h.mistakes.GetWeaknessAnalysis(c.Context(), userID, c.Query("level"))
	if err != nil {
		return respondError(c, err)
	}
	return c.JSON(Envelope[WeaknessAnalysisData]{Success: true, Data: data})
}
