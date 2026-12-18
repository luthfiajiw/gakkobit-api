package activity

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"testing"
	"time"

	"nihon-no-hikari-api/internal/testdb"
	"nihon-no-hikari-api/pkg/db"
	"nihon-no-hikari-api/pkg/utils"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
)

func TestHistoryDatabase(t *testing.T) {
	pool := testdb.New(t, 40)
	ctx := context.Background()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	owner, other, set, kanji := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	var level uuid.UUID
	exec(`INSERT INTO users(id,email,display_name,role,timezone)
		VALUES ($1,'history-owner@example.test','Owner','User','Asia/Jakarta'),
		       ($2,'history-other@example.test','Other','User','Asia/Jakarta')`, owner, other)
	if err := pool.QueryRow(ctx, `UPDATE levels SET is_active = true WHERE code = 'N5' RETURNING id`).Scan(&level); err != nil {
		t.Fatal(err)
	}
	exec(`INSERT INTO listening_sets(id,title,level_id,item_type,is_published)
		VALUES ($1,'Di Stasiun',$2,'kadai',true)`, set, level)
	exec(`INSERT INTO kanji(id,character,level_id,meanings_id,stroke_count,is_published)
		VALUES ($1,'食',$2,ARRAY['makan'],1,true)`, kanji, level)
	at := time.Date(2026, 12, 17, 18, 0, 0, 0, time.UTC)
	recordListening := func(user uuid.UUID, score int, submittedAt *time.Time) {
		exec(`INSERT INTO listening_attempts(user_id,set_id,mode,total_items,correct_count,score_percent,submitted_at)
			VALUES ($1,$2,'practice',10,$3,$4,$5)`, user, set, score/10, score, submittedAt)
	}
	recordListening(owner, 60, &at)
	testdb.Migrate(t, pool, 41, "up")
	recordListening(owner, 90, &at)
	recordListening(owner, 0, nil)
	recordListening(other, 20, &at)
	exec(`INSERT INTO srs_review_logs(user_id,item_type,item_id,rating,state_before,state_after,stability_after,difficulty_after,scheduled_days,reviewed_at,idempotency_key)
		VALUES ($1,'kanji',$2,1,0,1,1,1,1,$3,'first'), ($1,'kanji',$2,3,1,1,1,1,1,$3,'next')`, owner, kanji, at)
	clock := at
	service := &service{repo: NewRepository(pool), tx: db.NewTx(pool), clock: func() time.Time { return clock }}
	completionID := uuid.New()
	complete := PracticeCompleteRequest{Kind: KindKanjiPractice, ItemID: kanji, CompletionID: &completionID}
	if result, err := service.CompletePractice(ctx, owner, complete); err != nil || result.XPAwarded != XPPracticeComplete {
		t.Fatalf("first practice: %+v, %v", result, err)
	}
	clock = clock.AddDate(0, 0, 1)
	if result, err := service.CompletePractice(ctx, owner, complete); err != nil || result.XPAwarded != 0 {
		t.Fatalf("retry after day change: %+v, %v", result, err)
	}
	completionID = uuid.New()
	if result, err := service.CompletePractice(ctx, owner, complete); err != nil || result.XPAwarded != XPPracticeComplete {
		t.Fatalf("new practice: %+v, %v", result, err)
	}
	exec(`DELETE FROM listening_sets WHERE id = $1`, set)
	exec(`DELETE FROM kanji WHERE id = $1`, kanji)

	handler := historyHandler{pool: pool}
	app := fiber.New()
	app.Use(func(c fiber.Ctx) error {
		if c.Get("Authorization") == "Bearer test" {
			c.Locals(utils.UserIDKey, owner)
		}
		return c.Next()
	})
	app.Get("/history", handler.list)
	app.Get("/history/srs", handler.reviews)
	request := func(path string, status int) historyData {
		t.Helper()
		req := httptest.NewRequest("GET", path, nil)
		if status != 401 {
			req.Header.Set("Authorization", "Bearer test")
		}
		res, err := app.Test(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		if res.StatusCode != status {
			t.Fatalf("%s: got %d, want %d", path, res.StatusCode, status)
		}
		var payload historyResponse
		if status == 200 {
			if err := json.NewDecoder(res.Body).Decode(&payload); err != nil {
				t.Fatal(err)
			}
		}
		return payload.Data
	}
	request("/history", 401)
	request("/history?date_from=2026-12-19&date_to=2026-12-18", 400)
	page := request("/history?kind=listening_submitted&date_from=2026-12-18&limit=1", 200)
	if len(page.Items) != 1 || !page.Pagination.HasMore || page.Items[0].Title != "Di Stasiun" || page.Items[0].Action != nil {
		t.Fatalf("unexpected first listening page: %+v", page)
	}
	next := request("/history?kind=listening_submitted&date_from=2026-12-18&limit=1&cursor="+page.Pagination.NextCursor, 200)
	if len(next.Items) != 1 || next.Pagination.HasMore || next.Items[0].ID == page.Items[0].ID || next.Items[0].IsBackfilled == page.Items[0].IsBackfilled {
		t.Fatalf("unexpected remaining listening history: %+v", next)
	}
	practice := request("/history?kind=kanji_practiced", 200)
	if len(practice.Items) != 2 || practice.Items[0].Action != nil {
		t.Fatalf("unexpected repeated practice results: %+v", practice)
	}
	srs := request("/history?kind=srs_reviewed&search=%E9%A3%9F", 200)
	if len(srs.Items) != 1 || srs.Items[0].LocalDate != "2026-12-18" || srs.Items[0].Action == nil {
		t.Fatalf("unexpected review group: %+v", srs)
	}
	var counts struct {
		UniqueCards int `json:"unique_cards"`
		ReviewCount int `json:"review_count"`
	}
	if err := json.Unmarshal(srs.Items[0].Metadata, &counts); err != nil || counts.UniqueCards != 1 || counts.ReviewCount != 2 {
		t.Fatalf("unexpected review counts: %+v, %v", counts, err)
	}
	reviews := request("/history/srs?date=2026-12-18&item_type=kanji&search=%E9%A3%9F", 200)
	if len(reviews.Items) != 2 || reviews.Items[0].Title != "食" {
		t.Fatalf("unexpected review details: %+v", reviews)
	}
	exec(`DELETE FROM users WHERE id = $1`, owner)
	var count int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM learning_activity_logs WHERE user_id = $1`, owner).Scan(&count); err != nil || count != 0 {
		t.Fatalf("owner deletion left %d records: %v", count, err)
	}
	testdb.Migrate(t, pool, 41, "down")
}
