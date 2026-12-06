package kanji

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"
	"unicode/utf8"

	"nihon-no-hikari-api/pkg/kanastroke"
	"nihon-no-hikari-api/pkg/utils"

	"github.com/google/uuid"
)

const (
	SetSize              = 20
	MaxKotobaExamples    = 12
	MasteryStabilityDays = 21.0
)

// SetNamespaceUUID is the fixed UUIDv5 namespace for deterministic 20-kanji SRS set IDs.
var SetNamespaceUUID = uuid.MustParse("6f7a4c2d-9b3e-4d5a-8c1f-2e3b4a5d6c7e")

var CanonicalJLPTLevels = []string{"N5", "N4", "N3", "N2", "N1"}

var (
	ErrNotFound            = errors.New("kanji tidak ditemukan")
	ErrRadicalNotFound     = errors.New("radikal tidak ditemukan")
	ErrSetNotFound         = errors.New("set kanji tidak ditemukan")
	ErrConflict            = errors.New("kanji telah berubah; muat ulang sebelum menyimpan")
	ErrLevelAccessRequired = errors.New("akses level diperlukan untuk mempelajari kanji ini")
)

type LevelAccessChecker interface {
	CanAccessLevel(ctx context.Context, userID, levelID uuid.UUID) (bool, error)
}

type AllowAllLevelAccess struct{}

func (AllowAllLevelAccess) CanAccessLevel(context.Context, uuid.UUID, uuid.UUID) (bool, error) {
	return true, nil
}

// DeterministicSetID derives a stable UUIDv5 for a (level_id, set_number) 20-kanji SRS set.
func DeterministicSetID(levelID uuid.UUID, setNumber int) uuid.UUID {
	return uuid.NewSHA1(SetNamespaceUUID, []byte(fmt.Sprintf("kanji_set:%s:%d", levelID.String(), setNumber)))
}

type FieldErrors map[string]string

func (e FieldErrors) Error() string { return "periksa kembali kolom yang ditandai" }

type Furigana struct {
	Text    string `json:"text"`
	Reading string `json:"reading,omitempty"`
}

type Radical struct {
	ID          int16      `json:"id"`
	Character   string     `json:"character"`
	NameID      string     `json:"name_id"`
	StrokeCount int16      `json:"stroke_count"`
	CreatedAt   *time.Time `json:"created_at,omitempty"`
	UpdatedAt   *time.Time `json:"updated_at,omitempty"`
}

type KotobaExample struct {
	VocabularyID uuid.UUID  `json:"vocabulary_id"`
	TopicID      uuid.UUID  `json:"topic_id"`
	TopicTitle   string     `json:"topic_title"`
	Kanji        string     `json:"kanji"`
	Hiragana     string     `json:"hiragana"`
	Furigana     []Furigana `json:"furigana"`
	Romaji       string     `json:"romaji"`
	Translation  string     `json:"translation"`
	Level        string     `json:"level"`
}

type ManualExample struct {
	ID         uuid.UUID  `json:"id"`
	Word       string     `json:"word"`
	Reading    string     `json:"reading"`
	Furigana   []Furigana `json:"furigana"`
	MeaningID  string     `json:"meaning_id"`
	OrderIndex int        `json:"order_index"`
}

type ManualExampleInput struct {
	Word       string     `json:"word"`
	Reading    string     `json:"reading"`
	Furigana   []Furigana `json:"furigana"`
	MeaningID  string     `json:"meaning_id"`
	OrderIndex int        `json:"order_index,omitempty"`
}

type KanjiSummary struct {
	ID            uuid.UUID `json:"id"`
	Character     string    `json:"character"`
	Level         string    `json:"level"`
	OrderIndex    int       `json:"order_index"`
	MeaningsID    []string  `json:"meanings_id"`
	Onyomi        []string  `json:"onyomi"`
	Kunyomi       []string  `json:"kunyomi"`
	StrokeCount   int16     `json:"stroke_count"`
	Radical       *Radical  `json:"radical,omitempty"`
	Frequency     *int      `json:"frequency,omitempty"`
	HasStrokeData bool      `json:"has_stroke_data"`
}

type KanjiDetail struct {
	KanjiSummary
	StrokeData     *kanastroke.Data `json:"stroke_data,omitempty"`
	KotobaExamples []KotobaExample  `json:"kotoba_examples"`
	ManualExamples []ManualExample  `json:"manual_examples"`
	CreatedAt      time.Time        `json:"created_at"`
	UpdatedAt      time.Time        `json:"updated_at"`
}

type AdminKanjiSummary struct {
	ID            uuid.UUID  `json:"id"`
	Character     string     `json:"character"`
	Level         string     `json:"level"`
	LevelID       *uuid.UUID `json:"level_id,omitempty"`
	OrderIndex    int        `json:"order_index"`
	MeaningsID    []string   `json:"meanings_id"`
	MeaningsEN    []string   `json:"meanings_en"`
	Onyomi        []string   `json:"onyomi"`
	Kunyomi       []string   `json:"kunyomi"`
	StrokeCount   int16      `json:"stroke_count"`
	Radical       *Radical   `json:"radical,omitempty"`
	Frequency     *int       `json:"frequency,omitempty"`
	HasStrokeData bool       `json:"has_stroke_data"`
	SourceVersion string     `json:"source_version"`
	IsPublished   bool       `json:"is_published"`
	Version       int        `json:"version"`
	CreatedAt     time.Time  `json:"created_at"`
	UpdatedAt     time.Time  `json:"updated_at"`
}

type AdminKanjiDetail struct {
	AdminKanjiSummary
	StrokeData     *kanastroke.Data `json:"stroke_data,omitempty"`
	KotobaExamples []KotobaExample  `json:"kotoba_examples"`
	ManualExamples []ManualExample  `json:"manual_examples"`
}

type KanjiSetPreviewItem struct {
	ID         uuid.UUID `json:"id"`
	Character  string    `json:"character"`
	MeaningsID []string  `json:"meanings_id"`
}

type KanjiSet struct {
	SetID         uuid.UUID             `json:"set_id"`
	Level         string                `json:"level"`
	SetNumber     int                   `json:"set_number"`
	Title         string                `json:"title"`
	KanjiCount    int                   `json:"kanji_count"`
	KanjiPreview  []KanjiSetPreviewItem `json:"kanji_preview"`
	Enrolled      bool                  `json:"enrolled"`
	EnrolledAt    *time.Time            `json:"enrolled_at"`
	TotalCards    int                   `json:"total_cards"`
	NewCards      int                   `json:"new_cards"`
	LearningCards int                   `json:"learning_cards"`
	ReviewCards   int                   `json:"review_cards"`
	MasteredCards int                   `json:"mastered_cards"`
	DueCards      int                   `json:"due_cards"`
}

type ResolvedSet struct {
	SetID     uuid.UUID
	LevelID   uuid.UUID
	LevelCode string
	SetNumber int
	KanjiIDs  []uuid.UUID
}

type Filter struct {
	Level      string
	Status     string
	Search     string
	Pagination utils.PaginationParams
}

type UpdateKanjiInput struct {
	Level          string               `json:"level"`
	LevelID        *uuid.UUID           `json:"level_id,omitempty"`
	OrderIndex     int                  `json:"order_index"`
	MeaningsID     []string             `json:"meanings_id"`
	Onyomi         []string             `json:"onyomi"`
	Kunyomi        []string             `json:"kunyomi"`
	RadicalID      *int16               `json:"radical_id,omitempty"`
	Frequency      *int                 `json:"frequency,omitempty"`
	IsPublished    bool                 `json:"is_published"`
	Version        int                  `json:"version"`
	ManualExamples []ManualExampleInput `json:"manual_examples"`
}

type UpdateRadicalInput struct {
	NameID string `json:"name_id"`
}

type KanjiListResponse struct {
	Success bool                  `json:"success" example:"true"`
	Data    []KanjiSummary        `json:"data"`
	Meta    *utils.PaginationMeta `json:"meta,omitempty"`
}

type KanjiDetailResponse struct {
	Success bool        `json:"success" example:"true"`
	Data    KanjiDetail `json:"data"`
}

type KanjiSetsResponse struct {
	Success bool       `json:"success" example:"true"`
	Data    []KanjiSet `json:"data"`
}

type AdminKanjiListResponse struct {
	Success bool                  `json:"success" example:"true"`
	Data    []AdminKanjiSummary   `json:"data"`
	Meta    *utils.PaginationMeta `json:"meta,omitempty"`
}

type AdminKanjiDetailResponse struct {
	Success bool             `json:"success" example:"true"`
	Data    AdminKanjiDetail `json:"data"`
}

type RadicalsResponse struct {
	Success bool      `json:"success" example:"true"`
	Data    []Radical `json:"data"`
}

type RadicalResponse struct {
	Success bool    `json:"success" example:"true"`
	Data    Radical `json:"data"`
}

type ErrorResponse struct {
	Success     bool        `json:"success" example:"false"`
	Error       string      `json:"error"`
	FieldErrors FieldErrors `json:"field_errors,omitempty"`
}

// Internal projection rows

type PublishedSetKanjiRow struct {
	ID         uuid.UUID
	LevelID    uuid.UUID
	LevelCode  string
	Character  string
	MeaningsID []string
}

type SetSRSStats struct {
	SetID         uuid.UUID
	Enrolled      bool
	EnrolledAt    *time.Time
	TotalCards    int
	NewCards      int
	LearningCards int
	ReviewCards   int
	MasteredCards int
	DueCards      int
}

func validLevel(v string) bool {
	for _, code := range CanonicalJLPTLevels {
		if v == code {
			return true
		}
	}
	return false
}

func (f *Filter) Validate(admin bool) error {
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

func cleanStringList(items []string) []string {
	out := make([]string, 0, len(items))
	seen := make(map[string]struct{}, len(items))
	for _, raw := range items {
		v := strings.TrimSpace(raw)
		if v == "" {
			continue
		}
		if _, ok := seen[v]; ok {
			continue
		}
		seen[v] = struct{}{}
		out = append(out, v)
	}
	return out
}

func (in *UpdateKanjiInput) Validate() error {
	e := FieldErrors{}
	in.Level = strings.ToUpper(strings.TrimSpace(in.Level))
	if in.Level != "" && !validLevel(in.Level) {
		e["level"] = "Level harus salah satu dari N5, N4, N3, N2, atau N1."
	}
	if in.LevelID != nil && *in.LevelID == uuid.Nil {
		e["level_id"] = "level_id tidak valid."
	}
	if in.OrderIndex < 0 || in.OrderIndex > math.MaxInt32 {
		e["order_index"] = "Urutan harus antara 0 dan 2147483647."
	}
	in.MeaningsID = cleanStringList(in.MeaningsID)
	in.Onyomi = cleanStringList(in.Onyomi)
	in.Kunyomi = cleanStringList(in.Kunyomi)

	if in.RadicalID != nil && (*in.RadicalID < 1 || *in.RadicalID > 214) {
		e["radical_id"] = "radical_id harus antara 1 sampai 214."
	}
	if in.Frequency != nil && *in.Frequency < 1 {
		e["frequency"] = "frequency harus lebih dari 0."
	}
	if in.Version < 1 {
		e["version"] = "Versi kanji wajib dikirim."
	}
	if in.IsPublished {
		if len(in.MeaningsID) == 0 {
			e["meanings_id"] = "Arti bahasa Indonesia wajib diisi sebelum mempublikasikan kanji."
		}
		if in.Level == "" && in.LevelID == nil {
			e["level"] = "Level JLPT wajib diisi sebelum mempublikasikan kanji."
		}
	}

	if in.ManualExamples == nil {
		in.ManualExamples = make([]ManualExampleInput, 0)
	}
	for i := range in.ManualExamples {
		ex := &in.ManualExamples[i]
		prefix := fmt.Sprintf("manual_examples.%d.", i)
		ex.Word = strings.TrimSpace(ex.Word)
		ex.Reading = strings.TrimSpace(ex.Reading)
		ex.MeaningID = strings.TrimSpace(ex.MeaningID)
		if ex.Word == "" {
			e[prefix+"word"] = "Kata contoh wajib diisi."
		}
		if ex.Reading == "" {
			e[prefix+"reading"] = "Bacaan contoh wajib diisi."
		}
		if ex.MeaningID == "" {
			e[prefix+"meaning_id"] = "Arti contoh wajib diisi."
		}
		if len(ex.Furigana) == 0 && ex.Word != "" {
			reading := ex.Reading
			if ex.Word == ex.Reading {
				reading = ""
			}
			ex.Furigana = []Furigana{{Text: ex.Word, Reading: reading}}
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

func (in *UpdateRadicalInput) Validate() error {
	in.NameID = strings.TrimSpace(in.NameID)
	if utf8.RuneCountInString(in.NameID) > 120 {
		return FieldErrors{"name_id": "Nama radikal maksimal 120 karakter."}
	}
	return nil
}
