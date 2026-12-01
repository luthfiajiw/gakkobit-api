package notification

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"testing"
	"time"

	"nihon-no-hikari-api/pkg/utils"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
)

func TestNotificationHandlerUnsubscribe(t *testing.T) {
	secret := "handler-test-secret"
	userID := uuid.New()
	now := time.Date(2026, 5, 10, 12, 0, 0, 0, time.UTC)

	repo := &mockNotifRepo{lockAcquired: true}
	svc := &service{
		repo:       repo,
		hmacSecret: secret,
		clock:      func() time.Time { return now },
	}
	app := fiber.New()
	NewHandler(svc).RegisterRoutes(app)

	validToken, err := GenerateUnsubscribeToken(secret, userID, now)
	if err != nil {
		t.Fatal(err)
	}

	t.Run("GET with valid token returns 200 without auth header", func(t *testing.T) {
		req := httptest.NewRequest("GET", "/api/v1/notifications/unsubscribe?token="+validToken, nil)
		res, err := app.Test(req)
		if err != nil {
			t.Fatal(err)
		}
		if res.StatusCode != fiber.StatusOK {
			t.Fatalf("status=%d; want 200", res.StatusCode)
		}
		var out UnsubscribeResponse
		if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
			t.Fatal(err)
		}
		if !out.Success || out.Message != unsubscribeSuccessMessage {
			t.Fatalf("unexpected response: %+v", out)
		}
	})

	t.Run("POST with JSON body returns 200", func(t *testing.T) {
		body, _ := json.Marshal(UnsubscribeRequest{Token: validToken})
		req := httptest.NewRequest("POST", "/api/v1/notifications/unsubscribe", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		res, err := app.Test(req)
		if err != nil {
			t.Fatal(err)
		}
		if res.StatusCode != fiber.StatusOK {
			t.Fatalf("status=%d; want 200", res.StatusCode)
		}
	})

	t.Run("POST RFC 8058 one-click with query token and form body returns 200", func(t *testing.T) {
		req := httptest.NewRequest("POST", "/api/v1/notifications/unsubscribe?token="+validToken, bytes.NewBufferString("List-Unsubscribe=One-Click"))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		res, err := app.Test(req)
		if err != nil {
			t.Fatal(err)
		}
		if res.StatusCode != fiber.StatusOK {
			t.Fatalf("status=%d; want 200", res.StatusCode)
		}
	})

	t.Run("GET with missing or tampered token returns 400", func(t *testing.T) {
		for _, path := range []string{
			"/api/v1/notifications/unsubscribe",
			"/api/v1/notifications/unsubscribe?token=invalid.token",
		} {
			res, err := app.Test(httptest.NewRequest("GET", path, nil))
			if err != nil {
				t.Fatal(err)
			}
			if res.StatusCode != fiber.StatusBadRequest {
				t.Fatalf("path %s: status=%d; want 400", path, res.StatusCode)
			}
			var out utils.ErrorRes
			if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
				t.Fatal(err)
			}
			if out.Success || out.Error != ErrInvalidToken.Error() {
				t.Fatalf("unexpected error payload: %+v", out)
			}
		}
	})
}
