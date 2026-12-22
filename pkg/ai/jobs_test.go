package ai

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"

	"nihon-no-hikari-api/internal/testdb"
	"nihon-no-hikari-api/pkg/utils"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

func TestBackgroundDraftRoundTrip(t *testing.T) {
	ctx := context.Background()
	pool := testdb.New(t, 43)
	queue := NewJobQueue(pool, 5)
	engine := &Engine{Jobs: queue}
	owner := uuid.New()
	calls := 0
	type input struct {
		Topic string `json:"topic"`
		Level string `json:"level"`
	}
	app := fiber.New()
	app.Use(func(c fiber.Ctx) error {
		c.Locals(utils.UserIDKey, owner)
		return c.Next()
	})
	app.Post("/generate", Handler(engine, "reading", func(_ context.Context, user uuid.UUID, in input) (input, Meta, error) {
		calls++
		if user != owner {
			t.Fatalf("generator ran as %s, want %s", user, owner)
		}
		return in, Meta{1, 1, 1}, nil
	}))
	req := httptest.NewRequest("POST", "/generate?background=1", strings.NewReader(`{"topic":"駅","level":"N5"}`))
	req.Header.Set(fiber.HeaderContentType, fiber.MIMEApplicationJSON)
	res, err := app.Test(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != 202 {
		t.Fatalf("enqueue status %d", res.StatusCode)
	}
	var accepted struct{ Data Job }
	if err := json.NewDecoder(res.Body).Decode(&accepted); err != nil {
		t.Fatal(err)
	}
	job := accepted.Data
	if job.Status != "queued" || job.Topic != "駅" || job.Level != "N5" || calls != 0 {
		t.Fatalf("unexpected queued job: %+v (calls: %d)", job, calls)
	}
	if _, err := queue.get(ctx, uuid.New(), job.ID); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("another admin accessed the job: %v", err)
	}
	if !queue.runNext(ctx, []string{"reading"}) || queue.runNext(ctx, []string{"reading"}) || calls != 1 {
		t.Fatalf("job was not claimed exactly once, calls: %d", calls)
	}
	job, err = queue.get(ctx, owner, job.ID)
	if err != nil {
		t.Fatal(err)
	}
	var draft struct {
		Success bool
		Data    input
		Meta    Meta
	}
	if err := json.Unmarshal(job.Result, &draft); err != nil {
		t.Fatal(err)
	}
	if job.Status != "completed" || !draft.Success || draft.Data.Topic != "駅" || draft.Meta.ValidCount != 1 {
		t.Fatalf("unexpected stored draft: %+v (%s)", job, job.Result)
	}
	if _, err := pool.Exec(ctx, `UPDATE ai_generation_jobs SET created_at = now() - interval '25 hours' WHERE id = $1`, job.ID); err != nil {
		t.Fatal(err)
	}
	queue.cleanup(ctx)
	var remaining int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM ai_generation_jobs`).Scan(&remaining); err != nil || remaining != 0 {
		t.Fatalf("expired job was not removed: %d, %v", remaining, err)
	}
}
