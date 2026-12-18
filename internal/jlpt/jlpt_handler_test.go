package jlpt

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"nihon-no-hikari-api/pkg/utils"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
)

type stubMiddleware struct {
	userID uuid.UUID
	role   string
}

func (m stubMiddleware) AuthMiddleware() fiber.Handler {
	return func(c fiber.Ctx) error {
		c.Locals(utils.UserIDKey, m.userID)
		c.Locals(utils.UserRoleKey, m.role)
		return c.Next()
	}
}

func (m stubMiddleware) RequireRole(role string) fiber.Handler {
	return func(c fiber.Ctx) error {
		if m.role != role {
			return c.Status(fiber.StatusForbidden).JSON(ErrorResponse{Success: false, Error: "forbidden"})
		}
		return c.Next()
	}
}

func (m stubMiddleware) InvalidateSession(uuid.UUID) {}
func (m stubMiddleware) InvalidateUser(uuid.UUID)    {}

func TestHandlerRoutesAndZeroLeakageOverHTTP(t *testing.T) {
	repo := newMemRepo()
	now := time.Date(2026, 7, 1, 9, 0, 0, 0, time.UTC)
	svc := &service{
		repo:        repo,
		levelAccess: denyAllLevelAccess{},
		clock:       func() time.Time { return now },
	}
	_, err := SeedStarterPackages(t.Context(), svc, repo)
	if err != nil {
		t.Fatal(err)
	}

	studentID := uuid.New()
	app := fiber.New()
	h := NewHandler(svc, stubMiddleware{userID: studentID, role: "User"})
	h.RegisterRoutes(app)

	// 1. GET /api/v1/jlpt/blueprints
	res, err := app.Test(httptest.NewRequest(http.MethodGet, "/api/v1/jlpt/blueprints", nil))
	if err != nil || res.StatusCode != http.StatusOK {
		t.Fatalf("blueprints failed: status=%v err=%v", res.StatusCode, err)
	}

	// 2. Non-admin cannot access /api/v1/admin/jlpt/questions
	res, err = app.Test(httptest.NewRequest(http.MethodGet, "/api/v1/admin/jlpt/questions", nil))
	if err != nil || res.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for non-admin, got %d err=%v", res.StatusCode, err)
	}

	// 3. Start attempt on free N5 #1 package
	n5Pkg, _, _ := repo.GetPackageByCode(t.Context(), "n5-mock-1")
	res, err = app.Test(httptest.NewRequest(http.MethodPost, "/api/v1/jlpt/mock/packages/"+n5Pkg.ID.String()+"/attempts", nil))
	if err != nil || res.StatusCode != http.StatusCreated {
		t.Fatalf("start attempt failed: status=%d err=%v", res.StatusCode, err)
	}
	var startEnv Envelope[AttemptState]
	if err := json.NewDecoder(res.Body).Decode(&startEnv); err != nil {
		t.Fatal(err)
	}
	attID := startEnv.Data.AttemptID
	s1ID := startEnv.Data.Sessions[0].SessionAttemptID

	// 4. Start Session 1 -> verify raw JSON NEVER contains correct_index or explanation_html
	res, err = app.Test(httptest.NewRequest(http.MethodPost, "/api/v1/jlpt/mock/attempts/"+attID.String()+"/sessions/"+s1ID.String()+"/start", nil))
	if err != nil || res.StatusCode != http.StatusOK {
		t.Fatalf("start session 1 failed: status=%d err=%v", res.StatusCode, err)
	}
	var buf bytes.Buffer
	_, _ = buf.ReadFrom(res.Body)
	rawJSON := buf.String()
	if strings.Contains(rawJSON, "correct_index") || strings.Contains(rawJSON, "explanation_html") || strings.Contains(rawJSON, "is_correct") {
		t.Fatalf("SECURITY VIOLATION: active session leaked answer fields: %s", rawJSON)
	}

	// 5. Unknown field in PUT answers returns 400 validation_error
	badReq := httptest.NewRequest(http.MethodPut, "/api/v1/jlpt/mock/attempts/"+attID.String()+"/sessions/"+s1ID.String()+"/answers", strings.NewReader(`{"answers":[],"hack":true}`))
	badReq.Header.Set("Content-Type", "application/json")
	res, err = app.Test(badReq)
	if err != nil || res.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 on unknown JSON field, got %d err=%v", res.StatusCode, err)
	}
}
