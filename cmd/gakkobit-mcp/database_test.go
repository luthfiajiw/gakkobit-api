package main

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/go-playground/validator/v10"
	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/adaptor"
	"github.com/google/uuid"
	"nihon-no-hikari-api/config"
	"nihon-no-hikari-api/internal/auth"
	"nihon-no-hikari-api/internal/reading"
	"nihon-no-hikari-api/internal/testdb"
	"nihon-no-hikari-api/internal/user"
	"nihon-no-hikari-api/pkg/db"
	"nihon-no-hikari-api/pkg/jatokenizer"
	"nihon-no-hikari-api/pkg/middleware"
	"nihon-no-hikari-api/pkg/utils"
)

func TestMCPDraftDatabase(t *testing.T) {
	pool := testdb.New(t, 47)
	ctx := context.Background()
	userID, sessionID := uuid.New(), uuid.New()
	email := "mcp-draft@example.invalid"
	if _, err := pool.Exec(ctx, `INSERT INTO users(id,email,display_name,role) VALUES($1,$2,'MCP test','Admin')`, userID, email); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{JWTSecretKey: "isolated-access-secret-only-for-tests", JWTRefreshSecretKey: "isolated-refresh-secret-only-for-tests", SessionCacheTTL: time.Second}
	access, accessPayload, err := utils.CreateToken(sessionID, userID, email, time.Hour, cfg.JWTSecretKey)
	if err != nil {
		t.Fatal(err)
	}
	refresh, refreshPayload, err := utils.CreateToken(sessionID, userID, email, time.Hour, cfg.JWTRefreshSecretKey)
	if err != nil {
		t.Fatal(err)
	}
	repo := auth.NewRepository(pool)
	if err := repo.CreateSession(ctx, auth.UserSession{ID: sessionID, UserID: userID, RefreshToken: refresh, ExpiresAt: refreshPayload.ExpiresAt.Time}); err != nil {
		t.Fatal(err)
	}
	tx := db.NewTx(pool)
	mw := middleware.New(cfg, pool)
	app := fiber.New()
	auth.NewHandler(auth.NewService(tx, cfg, repo, user.NewRepository(pool), nil), utils.BodyValidator{Validator: validator.New()}, mw).RegisterRoutes(app)
	tokenizer, err := jatokenizer.NewIPATokenizer()
	if err != nil {
		t.Fatal(err)
	}
	reading.NewHandler(reading.NewService(tx, reading.NewRepository(pool), tokenizer, reading.AllowAllLevelAccess{}), mw).RegisterRoutes(app)
	api := httptest.NewServer(adaptor.FiberApp(app))
	defer api.Close()
	vault := &memoryVault{}
	sessionBytes, err := json.Marshal(auth.AuthSession{ID: sessionID, AccessToken: access, RefreshToken: refresh, AccessTokenExpiresAt: accessPayload.ExpiresAt.Time, RefreshTokenExpiresAt: refreshPayload.ExpiresAt.Time})
	if err != nil {
		t.Fatal(err)
	}
	vault.value = string(sessionBytes)
	client := connectTest(t, newClient(api.URL, vault))
	count := func() int {
		t.Helper()
		var n int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM readings`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	before := count()
	preview := func(hour string) map[string]any {
		return map[string]any{"feature": "reading", "action": "create", "request": map[string]any{"mode": "full", "level": "N5", "topic": "Stasiun", "paragraph_count": 1, "question_count": 1, "option_count": 2, "include_translation": true, "include_explanation": true}, "destination": map[string]any{"order_index": 1}, "candidate": map[string]any{"title": "駅で会います", "paragraphs": []any{map[string]any{"japanese": hour + "に駅で会います。", "indonesian": "Kami bertemu di stasiun."}}, "questions": []any{map[string]any{"prompt_text": "何時ですか。", "options": []string{hour, "十時"}, "correct_index": 0, "explanation": "Waktu disebutkan di bacaan.", "evidence": hour + "に駅で会います。"}}}}
	}
	first := outputMap(t, call(t, client, "gakkobit_preview", preview("八時")))["preview_id"].(string)
	last := outputMap(t, call(t, client, "gakkobit_preview", preview("九時")))["preview_id"].(string)
	if count() != before {
		t.Fatal("preview wrote a reading")
	}
	if !call(t, client, "gakkobit_save", map[string]any{"preview_id": first}).IsError {
		t.Fatal("stale preview accepted")
	}
	result := outputMap(t, call(t, client, "gakkobit_save", map[string]any{"preview_id": last}))
	ids, ok := result["saved_ids"].([]any)
	if !ok || len(ids) != 1 {
		t.Fatalf("unexpected result: %v", result)
	}
	if count() != before+1 {
		t.Fatal("expected exactly one reading")
	}
	detail := outputMap(t, call(t, client, "gakkobit_lookup", map[string]any{"resource": "reading", "id": ids[0]}))
	data, ok := detail["data"].(map[string]any)
	if !ok || data["body_raw"] != "九時に駅で会います。" || data["is_published"] != false {
		t.Fatalf("unexpected saved detail: %v", detail)
	}
}
