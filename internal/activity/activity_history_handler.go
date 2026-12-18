package activity

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"log/slog"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"nihon-no-hikari-api/pkg/middleware"
	"nihon-no-hikari-api/pkg/utils"

	"github.com/gofiber/fiber/v3"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/text/unicode/norm"
)

var historyKinds = map[string]bool{
	"": true, "lesson_completed": true, "course_completed": true, "quiz_submitted": true,
	"exam_submitted": true, "listening_submitted": true, "kanji_practiced": true,
	"grammar_practiced": true, "reading_completed": true, "speaking_assessed": true,
	"srs_reviewed": true, "jlpt_mock_completed": true, "placement_completed": true,
	"mistake_review_completed": true,
}

type historyPosition struct {
	Time time.Time `json:"time"`
	ID   string    `json:"id"`
}

type historyCursor struct {
	Position historyPosition `json:"position"`
	Snapshot time.Time       `json:"snapshot"`
	Scope    [7]string       `json:"scope"`
}

type historyItem struct {
	ID           string          `json:"id"`
	Kind         string          `json:"kind"`
	Title        string          `json:"title"`
	Level        *string         `json:"level"`
	OccurredAt   time.Time       `json:"occurred_at"`
	LocalDate    string          `json:"local_date"`
	IsBackfilled bool            `json:"is_backfilled"`
	Metadata     json.RawMessage `json:"metadata" swaggertype:"object"`
	Action       *historyAction  `json:"action"`
}

type historyAction struct {
	Type     string     `json:"type"`
	Target   string     `json:"target"`
	TargetID string     `json:"target_id"`
	ParentID string     `json:"parent_id,omitempty"`
	AsOf     *time.Time `json:"as_of,omitempty"`
}

type historyPagination struct {
	Limit      int    `json:"limit"`
	HasMore    bool   `json:"has_more"`
	NextCursor string `json:"next_cursor,omitempty"`
}

type historyData struct {
	Timezone   string            `json:"timezone"`
	Incomplete bool              `json:"history_may_be_incomplete"`
	Items      []historyItem     `json:"items"`
	Pagination historyPagination `json:"pagination"`
}

type historyResponse struct {
	Success bool        `json:"success"`
	Data    historyData `json:"data"`
}

type historyHandler struct {
	pool *pgxpool.Pool
}

func RegisterHistory(app *fiber.App, pool *pgxpool.Pool, auth middleware.Middleware) {
	h := historyHandler{pool: pool}
	group := app.Group("/api/v1/activity/history", auth.AuthMiddleware())
	group.Get("/", h.list)
	group.Get("/srs", h.reviews)
}

// list godoc
// @Summary Riwayat belajar pengguna
// @Tags Activity
// @Security BearerAuth
// @Param search query string false "Judul atau isi kartu"
// @Param kind query string false "Jenis aktivitas"
// @Param date_from query string false "Tanggal awal YYYY-MM-DD"
// @Param date_to query string false "Tanggal akhir YYYY-MM-DD"
// @Param limit query int false "Jumlah entri (1–100)"
// @Param cursor query string false "Cursor halaman berikutnya"
// @Success 200 {object} historyResponse
// @Failure 400 {object} utils.ErrorRes
// @Failure 401 {object} utils.ErrorRes
// @Failure 404 {object} utils.ErrorRes
// @Failure 500 {object} utils.ErrorRes
// @Router /activity/history [get]
func (h historyHandler) list(c fiber.Ctx) error {
	return h.read(c, false)
}

// reviews godoc
// @Summary Rincian review kartu pada satu tanggal
// @Tags Activity
// @Security BearerAuth
// @Param date query string true "Tanggal YYYY-MM-DD"
// @Param item_type query string true "kotoba, kanji atau grammar"
// @Param search query string false "Isi kartu yang disorot"
// @Param as_of query string false "Timestamp snapshot yang diberikan pada aksi expand_reviews"
// @Param limit query int false "Jumlah entri (1–100)"
// @Param cursor query string false "Cursor halaman berikutnya"
// @Success 200 {object} historyResponse
// @Failure 400 {object} utils.ErrorRes
// @Failure 401 {object} utils.ErrorRes
// @Failure 404 {object} utils.ErrorRes
// @Failure 500 {object} utils.ErrorRes
// @Router /activity/history/srs [get]
func (h historyHandler) reviews(c fiber.Ctx) error {
	return h.read(c, true)
}

func historyError(c fiber.Ctx, status int, message string) error {
	return c.Status(status).JSON(utils.ErrorRes{Success: false, Error: message})
}

func (h historyHandler) read(c fiber.Ctx, details bool) error {
	userID, err := getUserID(c)
	if err != nil {
		return historyError(c, 401, err.Error())
	}
	var timezone string
	var snapshot time.Time
	err = h.pool.QueryRow(c.Context(), `SELECT timezone, clock_timestamp() FROM users WHERE id = $1`, userID).Scan(&timezone, &snapshot)
	if errors.Is(err, pgx.ErrNoRows) {
		return historyError(c, 404, "Pengguna tidak ditemukan")
	}
	if err != nil {
		slog.ErrorContext(c.Context(), "read learning history settings", "error", err)
		return historyError(c, 500, "Gagal mengambil riwayat belajar")
	}
	loc, err := time.LoadLocation(timezone)
	if err != nil || timezone == "" || timezone == "Local" {
		timezone = "Asia/Jakarta"
		loc, _ = time.LoadLocation(timezone)
	}

	kind, from, to := c.Query("kind"), c.Query("date_from"), c.Query("date_to")
	itemType := ""
	if details {
		kind, from, to, itemType = "srs_reviewed", c.Query("date"), c.Query("date"), c.Query("item_type")
		if from == "" || (itemType != "kotoba" && itemType != "kanji" && itemType != "grammar") {
			return historyError(c, 400, "Tanggal dan jenis kartu wajib diisi")
		}
	}
	search := strings.TrimSpace(c.Query("search"))
	if !historyKinds[kind] || !utf8.ValidString(search) || utf8.RuneCountInString(search) > 150 || strings.ContainsRune(search, 0) {
		return historyError(c, 400, "Jenis aktivitas atau pencarian tidak valid")
	}
	search = norm.NFC.String(search)
	start, end, err := historyDateRange(from, to, loc)
	if err != nil {
		return historyError(c, 400, err.Error())
	}
	limit, err := strconv.Atoi(c.Query("limit", "20"))
	if err != nil || limit < 1 || limit > 100 {
		return historyError(c, 400, "Limit harus antara 1 dan 100")
	}
	var reviewSnapshot *time.Time
	if raw := c.Query("as_of"); details && raw != "" {
		parsed, err := time.Parse(time.RFC3339Nano, raw)
		if err != nil || parsed.After(snapshot) {
			return historyError(c, 400, "Snapshot riwayat tidak valid")
		}
		reviewSnapshot = &parsed
	}
	scope := [7]string{userID.String(), timezone, kind, from, to, search, itemType}
	cursor := historyCursor{Snapshot: snapshot, Scope: scope}
	if reviewSnapshot != nil {
		cursor.Snapshot = *reviewSnapshot
	}
	if raw := c.Query("cursor"); raw != "" {
		if len(raw) > 4096 {
			return historyError(c, 400, "Cursor tidak valid")
		}
		decoded, err := base64.RawURLEncoding.DecodeString(raw)
		if err != nil || json.Unmarshal(decoded, &cursor) != nil || cursor.Scope != scope ||
			cursor.Position.Time.IsZero() || cursor.Position.ID == "" || cursor.Snapshot.IsZero() || cursor.Snapshot.After(snapshot) ||
			(reviewSnapshot != nil && !cursor.Snapshot.Equal(*reviewSnapshot)) {
			return historyError(c, 400, "Cursor tidak valid")
		}
	}
	var after *time.Time
	if !cursor.Position.Time.IsZero() {
		after = &cursor.Position.Time
	}
	query := historyTimelineSQL
	if details {
		query = historyReviewsSQL
	}
	rows, err := h.pool.Query(c.Context(), query, userID, kind, start, end, search, timezone,
		cursor.Snapshot, after, cursor.Position.ID, limit+1, itemType)
	if err != nil {
		slog.ErrorContext(c.Context(), "query learning history", "error", err)
		return historyError(c, 500, "Gagal mengambil riwayat belajar")
	}
	defer rows.Close()
	result := historyData{Timezone: timezone, Incomplete: true, Items: make([]historyItem, 0, limit), Pagination: historyPagination{Limit: limit}}
	for rows.Next() {
		var item historyItem
		if err := rows.Scan(&item.ID, &item.Kind, &item.Title, &item.Level, &item.OccurredAt, &item.IsBackfilled, &item.Metadata, &item.Action); err != nil {
			slog.ErrorContext(c.Context(), "scan learning history", "error", err)
			return historyError(c, 500, "Gagal membaca riwayat belajar")
		}
		if len(result.Items) == limit {
			result.Pagination.HasMore = true
			break
		}
		item.LocalDate = item.OccurredAt.In(loc).Format(time.DateOnly)
		if item.Action != nil && item.Action.Type == "expand_reviews" {
			item.Action.AsOf = &cursor.Snapshot
		}
		result.Items = append(result.Items, item)
	}
	if rows.Err() != nil {
		slog.ErrorContext(c.Context(), "iterate learning history", "error", rows.Err())
		return historyError(c, 500, "Gagal membaca riwayat belajar")
	}
	if result.Pagination.HasMore {
		last := result.Items[len(result.Items)-1]
		cursor.Position = historyPosition{Time: last.OccurredAt, ID: last.ID}
		encoded, err := json.Marshal(cursor)
		if err != nil {
			return historyError(c, 500, "Gagal membuat cursor riwayat")
		}
		result.Pagination.NextCursor = base64.RawURLEncoding.EncodeToString(encoded)
	}
	c.Set("Cache-Control", "private, no-store")
	return c.JSON(historyResponse{Success: true, Data: result})
}

func historyDateRange(from, to string, loc *time.Location) (start, end *time.Time, err error) {
	for i, input := range []string{from, to} {
		if input == "" {
			continue
		}
		date, parseErr := time.ParseInLocation(time.DateOnly, input, loc)
		if parseErr != nil || date.Year() < 1 {
			return nil, nil, errors.New("Tanggal harus berformat YYYY-MM-DD")
		}
		if i == 0 {
			start = &date
		} else {
			nextDay := date.AddDate(0, 0, 1)
			end = &nextDay
		}
	}
	if start != nil && end != nil && !start.Before(*end) {
		return nil, nil, errors.New("Rentang tanggal tidak valid")
	}
	return start, end, nil
}
