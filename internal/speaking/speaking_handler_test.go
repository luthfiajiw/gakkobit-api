package speaking

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"testing"
	"time"

	"nihon-no-hikari-api/internal/speech"
	"nihon-no-hikari-api/pkg/utils"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
)

type testSpeakingAuth struct{ userID uuid.UUID }

func (a testSpeakingAuth) AuthMiddleware() fiber.Handler {
	return func(c fiber.Ctx) error {
		if c.Get("Authorization") == "" {
			return c.Status(fiber.StatusUnauthorized).JSON(utils.ErrorRes{Success: false, Error: "unauthorized"})
		}
		c.Locals(utils.UserIDKey, a.userID)
		return c.Next()
	}
}
func (a testSpeakingAuth) RequireRole(string) fiber.Handler { return a.AuthMiddleware() }
func (a testSpeakingAuth) InvalidateSession(uuid.UUID)      {}
func (a testSpeakingAuth) InvalidateUser(uuid.UUID)         {}

func TestSpeakingHandlerEndpoints(t *testing.T) {
	userID := uuid.New()
	repo := newMockSpeakingRepo()
	repo.timezones[userID] = "Asia/Jakarta"
	act := newMockActivityRecorder()
	toks := &mockTokenExchanger{
		data: speech.TokenData{
			Token:     "mock-token",
			Region:    "southeastasia",
			ExpiresAt: time.Date(2026, 5, 10, 12, 9, 0, 0, time.UTC),
		},
	}

	now := time.Date(2026, 5, 10, 12, 0, 0, 0, time.UTC)
	svc := &service{
		repo:           repo,
		activity:       act,
		tokens:         toks,
		levelAccess:    AllowAllLevelAccess{},
		dailyLimit:     1,
		maxDurationSec: 15,
		clock:          func() time.Time { return now },
	}
	h := NewHandler(svc, testSpeakingAuth{userID: userID})
	app := fiber.New()
	h.RegisterRoutes(app)

	// 1. All routes require auth
	for _, tc := range []struct{ method, path string }{
		{"GET", "/api/v1/speaking/quota"},
		{"POST", "/api/v1/speaking/assessment-token"},
		{"POST", "/api/v1/speaking/results"},
		{"GET", "/api/v1/speaking/shadowing"},
	} {
		res, err := app.Test(httptest.NewRequest(tc.method, tc.path, nil))
		if err != nil {
			t.Fatal(err)
		}
		if res.StatusCode != fiber.StatusUnauthorized {
			t.Fatalf("%s %s without auth: status=%d want 401", tc.method, tc.path, res.StatusCode)
		}
	}

	// 2. GET /api/v1/speaking/quota -> 200
	qReq := httptest.NewRequest("GET", "/api/v1/speaking/quota", nil)
	qReq.Header.Set("Authorization", "Bearer tok")
	qRes, err := app.Test(qReq)
	if err != nil || qRes.StatusCode != fiber.StatusOK {
		t.Fatalf("GET quota failed: status=%v err=%v", qRes, err)
	}
	var qOut QuotaResponse
	if err := json.NewDecoder(qRes.Body).Decode(&qOut); err != nil || !qOut.Success || qOut.Data.DailyLimit != 1 || qOut.Data.Remaining != 1 {
		t.Fatalf("unexpected quota body: %+v err=%v", qOut, err)
	}

	// 3. POST /api/v1/speaking/assessment-token -> 200 + Cache-Control: no-store
	tReq := httptest.NewRequest("POST", "/api/v1/speaking/assessment-token", nil)
	tReq.Header.Set("Authorization", "Bearer tok")
	tRes, err := app.Test(tReq)
	if err != nil || tRes.StatusCode != fiber.StatusOK {
		t.Fatalf("POST assessment-token failed: status=%v err=%v", tRes, err)
	}
	if tRes.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("expected Cache-Control: no-store, got %q", tRes.Header.Get("Cache-Control"))
	}
	var tOut AssessmentTokenResponse
	if err := json.NewDecoder(tRes.Body).Decode(&tOut); err != nil || !tOut.Success || tOut.Data.Token != "mock-token" {
		t.Fatalf("unexpected assessment token body: %+v err=%v", tOut, err)
	}

	// 4. POST /api/v1/speaking/results invalid payload -> 400 with field_errors
	badBody := []byte(`{"source_type":"kotoba","item_key":"","reference_text":"","duration_ms":20000}`)
	badReq := httptest.NewRequest("POST", "/api/v1/speaking/results", bytes.NewReader(badBody))
	badReq.Header.Set("Authorization", "Bearer tok")
	badReq.Header.Set("Content-Type", "application/json")
	badRes, err := app.Test(badReq)
	if err != nil || badRes.StatusCode != fiber.StatusBadRequest {
		t.Fatalf("expected 400 for invalid result payload, got %v err=%v", badRes, err)
	}

	// 5. POST /api/v1/speaking/results valid -> 200 (consumes 1/1 daily quota)
	goodBody, _ := json.Marshal(RecordResultRequest{
		SourceType:        SourceTypeKotoba,
		ItemKey:           "word:" + uuid.NewString(),
		Level:             "N5",
		ReferenceText:     "こんにちは",
		DurationMs:        1800,
		OverallScore:      88.5,
		AccuracyScore:     90,
		FluencyScore:      86,
		CompletenessScore: 91,
	})
	gReq := httptest.NewRequest("POST", "/api/v1/speaking/results", bytes.NewReader(goodBody))
	gReq.Header.Set("Authorization", "Bearer tok")
	gReq.Header.Set("Content-Type", "application/json")
	gRes, err := app.Test(gReq)
	if err != nil || gRes.StatusCode != fiber.StatusOK {
		t.Fatalf("valid POST results failed: status=%v err=%v", gRes, err)
	}

	// 6. Quota now exhausted -> assessment-token and results both return 429
	tReq2 := httptest.NewRequest("POST", "/api/v1/speaking/assessment-token", nil)
	tReq2.Header.Set("Authorization", "Bearer tok")
	tRes2, err := app.Test(tReq2)
	if err != nil || tRes2.StatusCode != fiber.StatusTooManyRequests {
		t.Fatalf("expected 429 on exhausted assessment-token, got %d err=%v", tRes2.StatusCode, err)
	}
	gReq2 := httptest.NewRequest("POST", "/api/v1/speaking/results", bytes.NewReader(goodBody))
	gReq2.Header.Set("Authorization", "Bearer tok")
	gReq2.Header.Set("Content-Type", "application/json")
	gRes2, err := app.Test(gReq2)
	if err != nil || gRes2.StatusCode != fiber.StatusTooManyRequests {
		t.Fatalf("expected 429 on exhausted results, got %d err=%v", gRes2.StatusCode, err)
	}

	// 7. GET /api/v1/speaking/shadowing invalid filter -> 400; valid -> 200
	sBad := httptest.NewRequest("GET", "/api/v1/speaking/shadowing?source=kanji", nil)
	sBad.Header.Set("Authorization", "Bearer tok")
	sBadRes, err := app.Test(sBad)
	if err != nil || sBadRes.StatusCode != fiber.StatusBadRequest {
		t.Fatalf("expected 400 for invalid shadowing source, got %d err=%v", sBadRes.StatusCode, err)
	}
	sOK := httptest.NewRequest("GET", "/api/v1/speaking/shadowing?level=N5&source=all&page=1&limit=10", nil)
	sOK.Header.Set("Authorization", "Bearer tok")
	sOKRes, err := app.Test(sOK)
	if err != nil || sOKRes.StatusCode != fiber.StatusOK {
		t.Fatalf("expected 200 for valid shadowing request, got %d err=%v", sOKRes.StatusCode, err)
	}

	// 8. Speech unconfigured returns 503 when quota is available
	repo.usage = make(map[string]int)
	toks.err = speech.ErrNotConfigured
	tReq3 := httptest.NewRequest("POST", "/api/v1/speaking/assessment-token", nil)
	tReq3.Header.Set("Authorization", "Bearer tok")
	tRes3, err := app.Test(tReq3)
	if err != nil || tRes3.StatusCode != fiber.StatusServiceUnavailable {
		t.Fatalf("expected 503 when speech unconfigured, got %d err=%v", tRes3.StatusCode, err)
	}
}
