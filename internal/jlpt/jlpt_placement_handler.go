package jlpt

import (
	"github.com/gofiber/fiber/v3"
)

func (h *Handler) RegisterPlacementRoutes(app *fiber.App, ps PlacementService) {
	h.placement = ps
	if ps == nil {
		return
	}
	student := app.Group("/api/v1/jlpt/placement", h.middleware.AuthMiddleware())
	student.Get("/status", h.studentPlacementStatus)
	student.Post("/dismiss-onboarding", h.studentPlacementDismissOnboarding)
	student.Post("/attempts", h.studentPlacementStartAttempt)
	student.Get("/attempts/:attemptId", h.studentPlacementGetAttempt)
	student.Post("/attempts/:attemptId/stages/:stageCode/submit", h.studentPlacementSubmitStage)
	student.Post("/attempts/:attemptId/abandon", h.studentPlacementAbandonAttempt)
}

func (h *Handler) studentPlacementStatus(c fiber.Ctx) error {
	c.Set("Cache-Control", "no-store")
	userID, err := getUserID(c)
	if err != nil {
		return c.Status(fiber.StatusUnauthorized).JSON(ErrorResponse{Success: false, Error: err.Error()})
	}
	data, err := h.placement.GetStatus(c.Context(), userID)
	if err != nil {
		return respondError(c, err)
	}
	return c.JSON(Envelope[PlacementStatusData]{Success: true, Data: data})
}

func (h *Handler) studentPlacementDismissOnboarding(c fiber.Ctx) error {
	c.Set("Cache-Control", "no-store")
	userID, err := getUserID(c)
	if err != nil {
		return c.Status(fiber.StatusUnauthorized).JSON(ErrorResponse{Success: false, Error: err.Error()})
	}
	data, err := h.placement.DismissOnboarding(c.Context(), userID)
	if err != nil {
		return respondError(c, err)
	}
	return c.JSON(Envelope[DismissOnboardingData]{Success: true, Data: data})
}

func (h *Handler) studentPlacementStartAttempt(c fiber.Ctx) error {
	c.Set("Cache-Control", "no-store")
	userID, err := getUserID(c)
	if err != nil {
		return c.Status(fiber.StatusUnauthorized).JSON(ErrorResponse{Success: false, Error: err.Error()})
	}
	data, createdNew, err := h.placement.StartOrResumeAttempt(c.Context(), userID)
	if err != nil {
		return respondError(c, err)
	}
	status := fiber.StatusOK
	if createdNew {
		status = fiber.StatusCreated
	}
	return c.Status(status).JSON(Envelope[PlacementAttemptDetail]{Success: true, Data: data})
}

func (h *Handler) studentPlacementGetAttempt(c fiber.Ctx) error {
	c.Set("Cache-Control", "no-store")
	userID, err := getUserID(c)
	if err != nil {
		return c.Status(fiber.StatusUnauthorized).JSON(ErrorResponse{Success: false, Error: err.Error()})
	}
	attemptID, err := parseUUIDParam(c, "attemptId", "placement attempt")
	if err != nil {
		return respondError(c, err)
	}
	data, err := h.placement.GetAttemptDetail(c.Context(), userID, attemptID)
	if err != nil {
		return respondError(c, err)
	}
	return c.JSON(Envelope[PlacementAttemptDetail]{Success: true, Data: data})
}

func (h *Handler) studentPlacementSubmitStage(c fiber.Ctx) error {
	c.Set("Cache-Control", "no-store")
	userID, err := getUserID(c)
	if err != nil {
		return c.Status(fiber.StatusUnauthorized).JSON(ErrorResponse{Success: false, Error: err.Error()})
	}
	attemptID, err := parseUUIDParam(c, "attemptId", "placement attempt")
	if err != nil {
		return respondError(c, err)
	}
	stageCode := PlacementStage(c.Params("stageCode"))
	req, err := decodeStrictJSON[SubmitPlacementStageRequest](c)
	if err != nil {
		return respondError(c, err)
	}
	data, err := h.placement.SubmitStage(c.Context(), userID, attemptID, stageCode, req)
	if err != nil {
		return respondError(c, err)
	}
	return c.JSON(Envelope[SubmitPlacementStageData]{Success: true, Data: data})
}

func (h *Handler) studentPlacementAbandonAttempt(c fiber.Ctx) error {
	c.Set("Cache-Control", "no-store")
	userID, err := getUserID(c)
	if err != nil {
		return c.Status(fiber.StatusUnauthorized).JSON(ErrorResponse{Success: false, Error: err.Error()})
	}
	attemptID, err := parseUUIDParam(c, "attemptId", "placement attempt")
	if err != nil {
		return respondError(c, err)
	}
	data, err := h.placement.AbandonAttempt(c.Context(), userID, attemptID)
	if err != nil {
		return respondError(c, err)
	}
	return c.JSON(Envelope[AbandonPlacementData]{Success: true, Data: data})
}
