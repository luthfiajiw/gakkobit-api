package grammar

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"
	"unicode/utf8"

	"nihon-no-hikari-api/pkg/contenthtml"
	"nihon-no-hikari-api/pkg/utils"

	"github.com/google/uuid"
)

const (
	MasteryStabilityDays = 21.0
)

var CanonicalJLPTLevels = []string{"N5", "N4", "N3", "N2", "N1"}

var (
	ErrTopicNotFound       = errors.New("topik tata bahasa tidak ditemukan")
	ErrPointNotFound       = errors.New("pola tata bahasa tidak ditemukan")
	ErrConflict            = errors.New("data telah berubah; muat ulang sebelum menyimpan")
	ErrLevelAccessRequired = errors.New("akses level diperlukan untuk mempelajari tata bahasa ini")
)

type LevelAccessChecker interface {
	CanAccessLevel(ctx context.Context, userID, levelID uuid.UUID) (bool, error)
}

type AllowAllLevelAccess struct{}

func (AllowAllLevelAccess) CanAccessLevel(context.Context, uuid.UUID, uuid.UUID) (bool, error) {
	return true, nil
}

type FieldErrors map[string]string

func (e FieldErrors) Error() string { return "periksa kembali kolom yang ditandai" }

type Furigana struct {
	Text    string `json:"text"`
	Reading string `json:"reading,omitempty"`
}

type TopicSummary struct {
	ID            uuid.UUID  `json:"id"`
	Title         string     `json:"title"`
	Description   string     `json:"description"`
	Level         string     `json:"level"`
	levelID       uuid.UUID  `json:"-"`
	OrderIndex    int        `json:"order_index"`
	PointCount    int        `json:"point_count"`
	Enrolled      bool       `json:"enrolled"`
	EnrolledAt    *time.Time `json:"enrolled_at"`
	TotalCards    int        `json:"total_cards"`
	NewCards      int        `json:"new_cards"`
	LearningCards int        `json:"learning_cards"`
	ReviewCards   int        `json:"review_cards"`
	MasteredCards int        `json:"mastered_cards"`
	DueCards      int        `json:"due_cards"`
}

type PointSummary struct {
	ID           uuid.UUID `json:"id"`
	TopicID      uuid.UUID `json:"topic_id"`
	TopicTitle   string    `json:"topic_title"`
	Level        string    `json:"level"`
	Pattern      string    `json:"pattern"`
	MeaningShort string    `json:"meaning_short"`
	Formula      []string  `json:"formula"`
	OrderIndex   int       `json:"order_index"`
	ExampleCount int       `json:"example_count"`
}

type TopicDetail struct {
	TopicSummary
	Points    []PointSummary `json:"points"`
	CreatedAt time.Time      `json:"created_at"`
	UpdatedAt time.Time      `json:"updated_at"`
}

type RelatedPointSummary struct {
	ID           uuid.UUID `json:"id"`
	TopicID      uuid.UUID `json:"topic_id"`
	Level        string    `json:"level"`
	Pattern      string    `json:"pattern"`
	MeaningShort string    `json:"meaning_short"`
}

type GrammarExample struct {
	ID             uuid.UUID  `json:"id"`
	Japanese       string     `json:"japanese"`
	Furigana       []Furigana `json:"furigana"`
	Indonesian     string     `json:"indonesian"`
	HighlightText  string     `json:"highlight_text"`
	HighlightStart *int       `json:"highlight_start"`
	HighlightEnd   *int       `json:"highlight_end"`
	Tokens         []string   `json:"tokens"`
	Distractors    []string   `json:"distractors"`
	OrderIndex     int        `json:"order_index"`
}

type PointDetail struct {
	ID              uuid.UUID             `json:"id"`
	TopicID         uuid.UUID             `json:"topic_id"`
	TopicTitle      string                `json:"topic_title"`
	Level           string                `json:"level"`
	Pattern         string                `json:"pattern"`
	MeaningShort    string                `json:"meaning_short"`
	Formula         []string              `json:"formula"`
	ExplanationHTML string                `json:"explanation_html"`
	NotesHTML       string                `json:"notes_html"`
	OrderIndex      int                   `json:"order_index"`
	Examples        []GrammarExample      `json:"examples"`
	RelatedPoints   []RelatedPointSummary `json:"related_points"`
	CreatedAt       time.Time             `json:"created_at"`
	UpdatedAt       time.Time             `json:"updated_at"`
}

type MistakeRecorder interface {
	RecordGrammarStarAnswer(ctx context.Context, userID, grammarPointID, exampleID uuid.UUID, levelCode string, isCorrect bool) error
}

type StarWindow struct {
	Prefix         string
	Suffix         string
	ExpectedTokens []string
	StarPosition   int
}

// ComputeStarWindow deterministically derives the 4-token ★ window and star position
// from an example's tokens and highlight_text so backend and frontend always agree.
func ComputeStarWindow(tokens []string, highlightText string) (StarWindow, bool) {
	n := len(tokens)
	if n < 4 {
		return StarWindow{}, false
	}
	hi := -1
	ht := strings.TrimSpace(highlightText)
	if ht != "" {
		for i, tok := range tokens {
			if strings.Contains(tok, ht) {
				hi = i
				break
			}
		}
	}
	windowStart := 0
	if hi >= 0 {
		windowStart = hi - 1
		if windowStart < 0 {
			windowStart = 0
		}
		if windowStart > n-4 {
			windowStart = n - 4
		}
	}
	expected := make([]string, 4)
	copy(expected, tokens[windowStart:windowStart+4])
	starPos := 2
	if hi >= windowStart && hi < windowStart+4 {
		starPos = hi - windowStart
	}
	return StarWindow{
		Prefix:         strings.Join(tokens[:windowStart], ""),
		Suffix:         strings.Join(tokens[windowStart+4:], ""),
		ExpectedTokens: expected,
		StarPosition:   starPos,
	}, true
}

type StarCheckRequest struct {
	ExampleID    uuid.UUID `json:"example_id"`
	PlacedTokens []string  `json:"placed_tokens"`
}

type StarCheckData struct {
	GrammarPointID    uuid.UUID `json:"grammar_point_id"`
	ExampleID         uuid.UUID `json:"example_id"`
	IsCorrect         bool      `json:"is_correct"`
	ExpectedTokens    []string  `json:"expected_tokens"`
	StarPosition      int       `json:"star_position"`
	ExpectedStarToken string    `json:"expected_star_token"`
	Japanese          string    `json:"japanese"`
	Indonesian        string    `json:"indonesian"`
}

type StarCheckResponse struct {
	Success bool          `json:"success"`
	Data    StarCheckData `json:"data"`
}

type AdminTopic struct {
	ID          uuid.UUID `json:"id"`
	Title       string    `json:"title"`
	Description string    `json:"description"`
	Level       string    `json:"level"`
	LevelID     uuid.UUID `json:"level_id"`
	OrderIndex  int       `json:"order_index"`
	IsPublished bool      `json:"is_published"`
	Version     int       `json:"version"`
	PointCount  int       `json:"point_count"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

type AdminPointSummary struct {
	ID           uuid.UUID `json:"id"`
	TopicID      uuid.UUID `json:"topic_id"`
	TopicTitle   string    `json:"topic_title"`
	Level        string    `json:"level"`
	LevelID      uuid.UUID `json:"level_id"`
	Pattern      string    `json:"pattern"`
	MeaningShort string    `json:"meaning_short"`
	Formula      []string  `json:"formula"`
	OrderIndex   int       `json:"order_index"`
	IsPublished  bool      `json:"is_published"`
	Version      int       `json:"version"`
	ExampleCount int       `json:"example_count"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}

type AdminPointDetail struct {
	AdminPointSummary
	ExplanationHTML string                `json:"explanation_html"`
	NotesHTML       string                `json:"notes_html"`
	RelatedPointIDs []uuid.UUID           `json:"related_point_ids"`
	RelatedPoints   []RelatedPointSummary `json:"related_points"`
	Examples        []GrammarExample      `json:"examples"`
}

type ResolvedTopic struct {
	TopicID   uuid.UUID
	LevelID   uuid.UUID
	LevelCode string
	PointIDs  []uuid.UUID
}

type TopicSRSStats struct {
	TopicID       uuid.UUID
	Enrolled      bool
	EnrolledAt    *time.Time
	TotalCards    int
	NewCards      int
	LearningCards int
	ReviewCards   int
	MasteredCards int
	DueCards      int
}

type TopicFilter struct {
	Level      string
	Status     string
	Search     string
	Pagination utils.PaginationParams
}

type PointFilter struct {
	Level      string
	TopicID    *uuid.UUID
	Status     string
	Search     string
	Pagination utils.PaginationParams
}

type TopicInput struct {
	Title       string     `json:"title"`
	Description string     `json:"description"`
	Level       string     `json:"level"`
	LevelID     *uuid.UUID `json:"level_id,omitempty"`
	OrderIndex  int        `json:"order_index"`
	IsPublished bool       `json:"is_published"`
	Version     int        `json:"version,omitempty"`
}

type ExampleInput struct {
	Japanese       string     `json:"japanese"`
	Furigana       []Furigana `json:"furigana"`
	Indonesian     string     `json:"indonesian"`
	HighlightText  string     `json:"highlight_text"`
	HighlightStart *int       `json:"highlight_start"`
	HighlightEnd   *int       `json:"highlight_end"`
	Tokens         []string   `json:"tokens"`
	Distractors    []string   `json:"distractors"`
	OrderIndex     int        `json:"order_index,omitempty"`
}

type PointInput struct {
	TopicID         uuid.UUID      `json:"topic_id"`
	Level           string         `json:"level"`
	LevelID         *uuid.UUID     `json:"level_id,omitempty"`
	Pattern         string         `json:"pattern"`
	MeaningShort    string         `json:"meaning_short"`
	Formula         []string       `json:"formula"`
	ExplanationHTML string         `json:"explanation_html"`
	NotesHTML       string         `json:"notes_html"`
	RelatedPointIDs []uuid.UUID    `json:"related_point_ids"`
	OrderIndex      int            `json:"order_index"`
	IsPublished     bool           `json:"is_published"`
	Version         int            `json:"version,omitempty"`
	Examples        []ExampleInput `json:"examples"`
}

type TopicsResponse struct {
	Success bool           `json:"success" example:"true"`
	Data    []TopicSummary `json:"data"`
}

type TopicDetailResponse struct {
	Success bool        `json:"success" example:"true"`
	Data    TopicDetail `json:"data"`
}

type PointsResponse struct {
	Success bool                  `json:"success" example:"true"`
	Data    []PointSummary        `json:"data"`
	Meta    *utils.PaginationMeta `json:"meta,omitempty"`
}

type PointDetailResponse struct {
	Success bool        `json:"success" example:"true"`
	Data    PointDetail `json:"data"`
}

type AdminTopicsResponse struct {
	Success bool                  `json:"success" example:"true"`
	Data    []AdminTopic          `json:"data"`
	Meta    *utils.PaginationMeta `json:"meta,omitempty"`
}

type AdminTopicResponse struct {
	Success bool       `json:"success" example:"true"`
	Data    AdminTopic `json:"data"`
}

type AdminPointsResponse struct {
	Success bool                  `json:"success" example:"true"`
	Data    []AdminPointSummary   `json:"data"`
	Meta    *utils.PaginationMeta `json:"meta,omitempty"`
}

type AdminPointDetailResponse struct {
	Success bool             `json:"success" example:"true"`
	Data    AdminPointDetail `json:"data"`
}

type StatusResponse struct {
	Success bool `json:"success" example:"true"`
}

type ErrorResponse struct {
	Success     bool        `json:"success" example:"false"`
	Error       string      `json:"error"`
	FieldErrors FieldErrors `json:"field_errors,omitempty"`
}

func validLevel(v string) bool {
	for _, code := range CanonicalJLPTLevels {
		if v == code {
			return true
		}
	}
	return false
}

func cleanTrimmedList(items []string, dedup bool) []string {
	out := make([]string, 0, len(items))
	var seen map[string]struct{}
	if dedup {
		seen = make(map[string]struct{}, len(items))
	}
	for _, raw := range items {
		v := strings.TrimSpace(raw)
		if v == "" {
			continue
		}
		if dedup {
			if _, ok := seen[v]; ok {
				continue
			}
			seen[v] = struct{}{}
		}
		out = append(out, v)
	}
	return out
}

func (f *TopicFilter) Validate(admin bool) error {
	e := FieldErrors{}
	f.Level = strings.ToUpper(strings.TrimSpace(f.Level))
	if f.Level != "" && !validLevel(f.Level) {
		e["level"] = "Level harus salah satu dari N5, N4, N3, N2, atau N1."
	}
	f.Status = strings.ToLower(strings.TrimSpace(f.Status))
	if f.Status != "" {
		if !admin || (f.Status != "all" && f.Status != "draft" && f.Status != "published") {
			e["status"] = "Status harus salah satu dari all, draft, atau published."
		}
	} else if admin {
		f.Status = "all"
	}
	f.Search = strings.TrimSpace(f.Search)
	if len(e) > 0 {
		return e
	}
	return nil
}

func (f *PointFilter) Validate(admin bool) error {
	e := FieldErrors{}
	f.Level = strings.ToUpper(strings.TrimSpace(f.Level))
	if f.Level != "" && !validLevel(f.Level) {
		e["level"] = "Level harus salah satu dari N5, N4, N3, N2, atau N1."
	}
	f.Status = strings.ToLower(strings.TrimSpace(f.Status))
	if f.Status != "" {
		if !admin || (f.Status != "all" && f.Status != "draft" && f.Status != "published") {
			e["status"] = "Status harus salah satu dari all, draft, atau published."
		}
	} else if admin {
		f.Status = "all"
	}
	if f.TopicID != nil && *f.TopicID == uuid.Nil {
		e["topic_id"] = "topic_id tidak valid."
	}
	f.Search = strings.TrimSpace(f.Search)
	if len(e) > 0 {
		return e
	}
	return nil
}

func (in *TopicInput) Validate(update bool) error {
	e := FieldErrors{}
	in.Title = strings.TrimSpace(in.Title)
	in.Description = strings.TrimSpace(in.Description)
	in.Level = strings.ToUpper(strings.TrimSpace(in.Level))

	if in.Title == "" || utf8.RuneCountInString(in.Title) > 160 {
		e["title"] = "Judul topik wajib diisi, maksimal 160 karakter."
	}
	if utf8.RuneCountInString(in.Description) > 500 {
		e["description"] = "Deskripsi topik maksimal 500 karakter."
	}
	if in.Level == "" && in.LevelID == nil {
		e["level"] = "Level JLPT wajib dipilih (N5–N1)."
	}
	if in.Level != "" && !validLevel(in.Level) {
		e["level"] = "Level harus salah satu dari N5, N4, N3, N2, atau N1."
	}
	if in.LevelID != nil && *in.LevelID == uuid.Nil {
		e["level_id"] = "level_id tidak valid."
	}
	if in.OrderIndex < 1 || in.OrderIndex > math.MaxInt32 {
		e["order_index"] = "Urutan harus antara 1 dan 2147483647."
	}
	if update && in.Version < 1 {
		e["version"] = "Versi topik wajib dikirim."
	}
	if len(e) > 0 {
		return e
	}
	return nil
}

func (in *PointInput) Validate(update bool, selfID uuid.UUID) error {
	e := FieldErrors{}
	in.Level = strings.ToUpper(strings.TrimSpace(in.Level))
	in.Pattern = strings.TrimSpace(in.Pattern)
	in.MeaningShort = strings.TrimSpace(in.MeaningShort)

	if in.TopicID == uuid.Nil {
		e["topic_id"] = "Topik tata bahasa wajib dipilih."
	}
	if in.Level != "" && !validLevel(in.Level) {
		e["level"] = "Level harus salah satu dari N5, N4, N3, N2, atau N1."
	}
	if in.LevelID != nil && *in.LevelID == uuid.Nil {
		e["level_id"] = "level_id tidak valid."
	}
	if in.Pattern == "" || utf8.RuneCountInString(in.Pattern) > 160 {
		e["pattern"] = "Pola tata bahasa wajib diisi, maksimal 160 karakter."
	}
	if in.MeaningShort == "" || utf8.RuneCountInString(in.MeaningShort) > 240 {
		e["meaning_short"] = "Arti singkat wajib diisi, maksimal 240 karakter."
	}
	if in.OrderIndex < 1 || in.OrderIndex > math.MaxInt32 {
		e["order_index"] = "Urutan harus antara 1 dan 2147483647."
	}
	if update && in.Version < 1 {
		e["version"] = "Versi pola tata bahasa wajib dikirim."
	}

	in.Formula = cleanTrimmedList(in.Formula, false)
	in.ExplanationHTML = strings.TrimSpace(contenthtml.HTML(in.ExplanationHTML))
	in.NotesHTML = strings.TrimSpace(contenthtml.HTML(in.NotesHTML))

	dedupRelated := make([]uuid.UUID, 0, len(in.RelatedPointIDs))
	seenRelated := make(map[uuid.UUID]struct{}, len(in.RelatedPointIDs))
	for _, rid := range in.RelatedPointIDs {
		if rid == uuid.Nil {
			e["related_point_ids"] = "related_point_ids mengandung UUID tidak valid."
			break
		}
		if update && selfID != uuid.Nil && rid == selfID {
			e["related_point_ids"] = "Pola tata bahasa tidak boleh mereferensikan dirinya sendiri."
			break
		}
		if _, dup := seenRelated[rid]; dup {
			continue
		}
		seenRelated[rid] = struct{}{}
		dedupRelated = append(dedupRelated, rid)
	}
	in.RelatedPointIDs = dedupRelated

	if in.Examples == nil {
		in.Examples = make([]ExampleInput, 0)
	}
	for i := range in.Examples {
		ex := &in.Examples[i]
		prefix := fmt.Sprintf("examples.%d.", i)
		ex.Japanese = strings.TrimSpace(ex.Japanese)
		ex.Indonesian = strings.TrimSpace(ex.Indonesian)
		ex.HighlightText = strings.TrimSpace(ex.HighlightText)
		ex.Tokens = cleanTrimmedList(ex.Tokens, false)
		ex.Distractors = cleanTrimmedList(ex.Distractors, true)

		if ex.Japanese == "" {
			e[prefix+"japanese"] = "Kalimat Jepang wajib diisi."
		}
		if ex.Indonesian == "" {
			e[prefix+"indonesian"] = "Terjemahan Indonesia wajib diisi."
		}

		runeLen := utf8.RuneCountInString(ex.Japanese)
		if (ex.HighlightStart != nil) != (ex.HighlightEnd != nil) {
			e[prefix+"highlight"] = "highlight_start dan highlight_end harus diisi bersamaan."
		} else if ex.HighlightStart != nil && ex.HighlightEnd != nil {
			start, end := *ex.HighlightStart, *ex.HighlightEnd
			if start < 0 || end <= start || end > runeLen {
				e[prefix+"highlight"] = "Rentang highlight_start/highlight_end di luar panjang kalimat Jepang."
			} else if ex.HighlightText == "" && ex.Japanese != "" {
				runes := []rune(ex.Japanese)
				ex.HighlightText = string(runes[start:end])
			}
		} else if ex.HighlightText != "" && ex.Japanese != "" {
			if !strings.Contains(ex.Japanese, ex.HighlightText) {
				e[prefix+"highlight_text"] = "highlight_text harus terdapat di dalam kalimat Jepang."
			}
		}

		if len(ex.Furigana) == 0 && ex.Japanese != "" {
			ex.Furigana = []Furigana{{Text: ex.Japanese}}
		} else {
			for j := range ex.Furigana {
				ex.Furigana[j].Text = strings.TrimSpace(ex.Furigana[j].Text)
				ex.Furigana[j].Reading = strings.TrimSpace(ex.Furigana[j].Reading)
				if ex.Furigana[j].Text == "" {
					e[prefix+"furigana"] = "Teks segmen furigana tidak boleh kosong."
					break
				}
			}
		}
		ex.OrderIndex = i + 1
	}

	if len(e) > 0 {
		return e
	}
	return nil
}
