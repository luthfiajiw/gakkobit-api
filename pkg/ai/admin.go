package ai

import (
	"context"
	"errors"
	"log/slog"
	"strconv"
	"strings"
	"unicode/utf8"

	"nihon-no-hikari-api/pkg/middleware"
	"nihon-no-hikari-api/pkg/utils"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

type UsageSummary struct {
	Feature      string `json:"feature"`
	Model        string `json:"model"`
	Attempts     int64  `json:"attempts"`
	Partial      int64  `json:"partial"`
	Failed       int64  `json:"failed"`
	Pending      int64  `json:"pending"`
	InputTokens  int64  `json:"input_tokens"`
	OutputTokens int64  `json:"output_tokens"`
	CostMicroUSD int64  `json:"cost_microusd"`
	Valid        int64  `json:"valid_count"`
}

func RegisterAdmin(app *fiber.App, m middleware.Middleware, engine *Engine, jobs *JobQueue) {
	admin := app.Group("/api/v1/admin/ai", m.AuthMiddleware(), m.RequireRole("Admin"), func(c fiber.Ctx) error {
		c.Set(fiber.HeaderCacheControl, "no-store")
		if user, ok := c.Locals(utils.UserIDKey).(uuid.UUID); !ok || user == uuid.Nil {
			return respond(c, 401, "unauthorized", "sesi admin diperlukan")
		}
		return c.Next()
	})
	admin.Get("/jobs", jobs.listJobs)
	admin.Get("/jobs/:id", jobs.getJob)
	admin.Delete("/jobs/:id", jobs.deleteJob)
	admin.Get("/usage", jobs.usage)
	admin.Post("/review", Handler(engine, "review", func(ctx context.Context, user uuid.UUID, request reviewRequest) (reviewResult, Meta, error) {
		return review(ctx, engine, user, request)
	}))
}

// @Summary Daftar pekerjaan AI milik admin yang masuk
// @Tags Admin AI
// @Produce json
// @Security BearerAuth
// @Success 200 {object} object{success=bool,data=[]Job}
// @Failure 401,403,503 {object} ErrorResponse
// @Router /admin/ai/jobs [get]
func (q *JobQueue) listJobs(c fiber.Ctx) error {
	user, ok := utils.GetUserID(c)
	if !ok {
		return respond(c, 401, "unauthorized", "sesi admin diperlukan")
	}
	jobs, err := q.list(c.Context(), user)
	if err != nil {
		return aiAdminFailure(c, err)
	}
	return c.JSON(fiber.Map{"success": true, "data": jobs})
}

// @Summary Baca pekerjaan AI dan hasil drafnya
// @Tags Admin AI
// @Produce json
// @Security BearerAuth
// @Param id path string true "UUID pekerjaan milik admin"
// @Success 200 {object} object{success=bool,data=Job}
// @Failure 400,401,403,404,503 {object} ErrorResponse
// @Router /admin/ai/jobs/{id} [get]
func (q *JobQueue) getJob(c fiber.Ctx) error {
	user, ok := utils.GetUserID(c)
	if !ok {
		return respond(c, 401, "unauthorized", "sesi admin diperlukan")
	}
	id, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return respond(c, 400, "invalid_request", "ID pekerjaan tidak valid")
	}
	job, err := q.get(c.Context(), user, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return respond(c, 404, "not_found", "pekerjaan tidak ditemukan atau sudah kedaluwarsa")
	}
	if err != nil {
		return aiAdminFailure(c, err)
	}
	return c.JSON(fiber.Map{"success": true, "data": job})
}

// @Summary Batalkan pekerjaan antre atau hapus hasil AI milik admin
// @Tags Admin AI
// @Produce json
// @Security BearerAuth
// @Param id path string true "UUID pekerjaan"
// @Success 204
// @Failure 400,401,403,409,503 {object} ErrorResponse
// @Router /admin/ai/jobs/{id} [delete]
func (q *JobQueue) deleteJob(c fiber.Ctx) error {
	user, ok := utils.GetUserID(c)
	if !ok {
		return respond(c, 401, "unauthorized", "sesi admin diperlukan")
	}
	id, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return respond(c, 400, "invalid_request", "ID pekerjaan tidak valid")
	}
	tag, err := q.pool.Exec(c.Context(), `DELETE FROM ai_generation_jobs WHERE id = $1 AND user_id = $2
		AND status <> 'running'`, id, user)
	if err != nil {
		return aiAdminFailure(c, err)
	}
	if tag.RowsAffected() == 0 {
		return respond(c, 409, "job_not_removable", "pekerjaan tidak tersedia atau sedang diproses")
	}
	return c.SendStatus(204)
}

// @Summary Ringkasan pemakaian AI seluruh aplikasi per modul dan model
// @Tags Admin AI
// @Produce json
// @Security BearerAuth
// @Param days query int false "Jumlah hari dalam UTC (1–90)" default(30)
// @Success 200 {object} object{success=bool,data=[]UsageSummary}
// @Failure 400,401,403,503 {object} ErrorResponse
// @Router /admin/ai/usage [get]
func (q *JobQueue) usage(c fiber.Ctx) error {
	days, err := strconv.Atoi(c.Query("days", "30"))
	if err != nil || days < 1 || days > 90 {
		return respond(c, 400, "invalid_request", "periode penggunaan harus 1–90 hari")
	}
	rows, err := q.pool.Query(c.Context(), `SELECT feature, model, count(*),
		count(*) FILTER (WHERE status = 'partial'), count(*) FILTER (WHERE status = 'failed'),
		count(*) FILTER (WHERE status = 'pending'), COALESCE(sum(input_tokens), 0), COALESCE(sum(output_tokens), 0),
		COALESCE(sum(cost_microusd), 0)::bigint, COALESCE(sum(valid_count), 0)
		FROM ai_generation_logs WHERE created_at >= date_trunc('day', now(), 'UTC') - ($1::int - 1) * interval '1 day'
		GROUP BY feature, model ORDER BY feature, model`, days)
	if err != nil {
		return aiAdminFailure(c, err)
	}
	defer rows.Close()
	result := make([]UsageSummary, 0)
	for rows.Next() {
		var row UsageSummary
		if err := rows.Scan(&row.Feature, &row.Model, &row.Attempts, &row.Partial, &row.Failed,
			&row.Pending, &row.InputTokens, &row.OutputTokens, &row.CostMicroUSD, &row.Valid); err != nil {
			return aiAdminFailure(c, err)
		}
		result = append(result, row)
	}
	if err := rows.Err(); err != nil {
		return aiAdminFailure(c, err)
	}
	return c.JSON(fiber.Map{"success": true, "data": result})
}

func aiAdminFailure(c fiber.Ctx, err error) error {
	slog.Error("AI admin request", "error", err)
	return respond(c, 503, "unavailable", ErrUnavailable.Error())
}

type reviewRequest struct {
	Level   string `json:"level"`
	Feature string `json:"feature"`
	Content string `json:"content"`
}

type reviewFinding struct {
	Severity   string `json:"severity"`
	Quote      string `json:"quote"`
	Issue      string `json:"issue"`
	Suggestion string `json:"suggestion"`
}

type reviewResult struct {
	Summary  string          `json:"summary"`
	Findings []reviewFinding `json:"findings"`
}

// @Summary Tinjau bahasa, level, dan jawaban pada draf
// @Tags Admin AI
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param input body reviewRequest true "Teks yang ditinjau"
// @Param background query int false "Isi 1 untuk menambahkan pekerjaan ke antrean"
// @Success 200 {object} Response{data=reviewResult}
// @Success 202 {object} Response{data=Job}
// @Failure 400,401,403,429,502,503 {object} ErrorResponse
// @Router /admin/ai/review [post]
func review(ctx context.Context, engine *Engine, user uuid.UUID, r reviewRequest) (reviewResult, Meta, error) {
	r.Content = strings.TrimSpace(r.Content)
	if (!ValidLevel(r.Level) && r.Level != "KANA") || r.Content == "" || utf8.RuneCountInString(r.Content) > 20000 ||
		utf8.RuneCountInString(r.Feature) > 80 {
		return reviewResult{}, Meta{}, errors.New("isi level dan materi maksimal 20.000 karakter")
	}
	prompt := Prompt{
		Name: "content_review_v1", MaxOutputTokens: 4500,
		Instructions: "Tinjau materi untuk admin. Periksa kealamian bahasa Jepang, partikel, furigana, terjemahan Indonesia, level, kecocokan stimulus, dan kunci. Laporkan temuan yang beralasan, severity critical/warning/note, quote berupa kutipan persis dari content, issue dan suggestion dalam bahasa Indonesia. Maksimal 12 temuan; bila tidak menemukan kesalahan kembalikan daftar kosong dengan ringkasan. Beri saran, jangan mengklaim materi tersertifikasi.",
		Schema: Object(map[string]Schema{
			"summary":  String(),
			"findings": Array(Object(map[string]Schema{"severity": String(), "quote": String(), "issue": String(), "suggestion": String()})),
		}),
	}
	return Generate(ctx, engine, user, "review", "review", r, prompt, 1, func(out *reviewResult) (int, int) {
		out.Summary = strings.TrimSpace(out.Summary)
		if out.Summary == "" {
			return 1, 0
		}
		valid := make([]reviewFinding, 0)
		seen := make(map[string]bool)
		for _, finding := range out.Findings {
			key := Key(finding.Quote + "\n" + finding.Issue)
			if strings.TrimSpace(finding.Quote) == "" || !strings.Contains(r.Content, finding.Quote) ||
				strings.TrimSpace(finding.Issue) == "" || strings.TrimSpace(finding.Suggestion) == "" || seen[key] {
				continue
			}
			switch finding.Severity {
			case "critical", "warning", "note":
				seen[key] = true
				valid = append(valid, finding)
			}
			if len(valid) == 12 {
				break
			}
		}
		out.Findings = valid
		return 1, 1
	})
}
