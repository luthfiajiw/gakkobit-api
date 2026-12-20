package kotoba

import (
	"errors"
	"fmt"
	"math"
	"strings"
	"time"
	"unicode/utf8"

	"nihon-no-hikari-api/pkg/utils"

	"github.com/google/uuid"
)

const (
	MaxCoverBytes   = 2 * 1024 * 1024
	MediaRetention  = 24 * time.Hour
	CleanupInterval = 5 * time.Minute
)

var (
	ErrNotFound    = errors.New("topik tidak ditemukan")
	ErrConflict    = errors.New("topik telah berubah; muat ulang sebelum menyimpan")
	ErrUnavailable = errors.New("penyimpanan media belum tersedia")
	ErrStorage     = errors.New("layanan penyimpanan media gagal")
	ErrTooLarge    = errors.New("ukuran file melebihi batas")
)

type FieldErrors map[string]string

func (e FieldErrors) Error() string { return "periksa kembali kolom yang ditandai" }

type Furigana struct {
	Text    string `json:"text"`
	Reading string `json:"reading,omitempty"`
}
type Example struct {
	Japanese   string `json:"japanese"`
	Indonesian string `json:"indonesian"`
}

// VocabularyType mirrors the public.kotoba_vocabulary_type enum. Clients render
// the Indonesian label (e.g. "Kata Kerja" for verb).
type VocabularyType string

const (
	TypeVerb         VocabularyType = "verb"
	TypeAdjective    VocabularyType = "adjective"
	TypeAdverb       VocabularyType = "adverb"
	TypeQuestionWord VocabularyType = "question_word"
	TypeNoun         VocabularyType = "noun"
	TypeFamilyMember VocabularyType = "family_member"
	TypeCounter      VocabularyType = "counter"
	TypeDayDateMonth VocabularyType = "day_date_month"
	TypeOther        VocabularyType = "other"
)

// VocabularyTypes lists every accepted type in display order.
var VocabularyTypes = []VocabularyType{TypeVerb, TypeAdjective, TypeAdverb, TypeQuestionWord, TypeNoun, TypeFamilyMember, TypeCounter, TypeDayDateMonth, TypeOther}

func (t VocabularyType) Valid() bool {
	for _, v := range VocabularyTypes {
		if t == v {
			return true
		}
	}
	return false
}

type WordFields struct {
	Kanji       string         `json:"kanji"`
	Hiragana    string         `json:"hiragana"`
	Furigana    []Furigana     `json:"furigana"`
	Romaji      string         `json:"romaji"`
	Translation string         `json:"translation"`
	Example     Example        `json:"example"`
	Type        VocabularyType `json:"type" enums:"verb,adjective,adverb,question_word,noun,family_member,counter,day_date_month,other" default:"other"`
}
type VocabularyInput struct {
	ID *uuid.UUID `json:"id,omitempty"`
	WordFields
}
type TopicInput struct {
	Title        string            `json:"title" maxLength:"160"`
	Level        string            `json:"level" enums:"N5,N4,N3,N2,N1"`
	Category     string            `json:"category" enums:"Dasar,Populer,Pemula"`
	Description  string            `json:"description" maxLength:"200"`
	OrderIndex   int               `json:"order_index" minimum:"1"`
	IsActive     bool              `json:"is_active"`
	IsVisible    bool              `json:"is_visible"`
	CoverMediaID uuid.UUID         `json:"cover_media_id"`
	Version      int64             `json:"version,omitempty"`
	Vocabulary   []VocabularyInput `json:"vocabulary"`
}
type Vocabulary struct {
	ID uuid.UUID `json:"id"`
	WordFields
	OrderIndex int `json:"order_index"`
}
type Topic struct {
	ID                 uuid.UUID    `json:"id"`
	Title              string       `json:"title"`
	Level              string       `json:"level"`
	Category           string       `json:"category"`
	Description        string       `json:"description"`
	OrderIndex         int          `json:"order_index"`
	IsActive           *bool        `json:"is_active,omitempty"`
	IsVisible          *bool        `json:"is_visible,omitempty"`
	CoverMediaID       *uuid.UUID   `json:"cover_media_id,omitempty"`
	CoverURL           string       `json:"cover_url"`
	MediaURLsExpiresAt *time.Time   `json:"media_urls_expires_at,omitempty"` // Deprecated: always omitted for public bucket URLs.
	Version            *int64       `json:"version,omitempty"`
	VocabularyCount    int          `json:"vocabulary_count"`
	ExerciseCount      int          `json:"exercise_count"`
	CreatedAt          time.Time    `json:"created_at"`
	UpdatedAt          time.Time    `json:"updated_at"`
	Vocabulary         []Vocabulary `json:"vocabulary,omitempty"`
	CoverBucket        string       `json:"-"`
	CoverPath          string       `json:"-"`
}
type Media struct {
	ID           uuid.UUID  `json:"id"`
	Kind         string     `json:"kind"`
	URL          string     `json:"url"`
	URLExpiresAt *time.Time `json:"url_expires_at,omitempty"` // Deprecated: always omitted for public bucket URLs.
	MIMEType     string     `json:"mime_type"`
	SizeBytes    int64      `json:"size_bytes"`
	Bucket       string     `json:"-"`
	ObjectPath   string     `json:"-"`
	UploadedBy   uuid.UUID  `json:"-"`
	Status       string     `json:"-"`
	Attempts     int        `json:"-"`
}
type Filter struct {
	Level, Category, Search, Status, Sort string
	Pagination                            utils.PaginationParams
}
type TopicResponse struct {
	Success bool  `json:"success"`
	Data    Topic `json:"data"`
}
type TopicsResponse struct {
	Success bool                  `json:"success"`
	Data    []Topic               `json:"data"`
	Meta    *utils.PaginationMeta `json:"meta,omitempty"`
}
type MediaResponse struct {
	Success bool  `json:"success"`
	Data    Media `json:"data"`
}
type StatusResponse struct {
	Success bool `json:"success"`
}
type ErrorResponse struct {
	Success     bool        `json:"success"`
	Error       string      `json:"error"`
	FieldErrors FieldErrors `json:"field_errors,omitempty"`
}

func validLevel(v string) bool { return v == "N5" || v == "N4" || v == "N3" || v == "N2" || v == "N1" }
func (f *Filter) Validate(admin bool) error {
	e := FieldErrors{}
	if f.Level != "" && !validLevel(f.Level) {
		e["level"] = "Level tidak valid."
	}
	if f.Status != "" && (!admin || (f.Status != "all" && f.Status != "active" && f.Status != "inactive")) {
		e["status"] = "Status tidak valid."
	}
	f.Category = strings.TrimSpace(f.Category)
	if f.Category != "" && f.Category != "all" && f.Category != "Dasar" && f.Category != "Populer" && f.Category != "Pemula" {
		e["category"] = "Parameter category harus salah satu dari Dasar, Populer, Pemula, atau all"
	}
	if f.Sort == "" {
		if admin {
			f.Sort = "order"
		} else {
			f.Sort = "newest"
		}
	}
	if f.Sort != "order" && f.Sort != "title" && (admin || (f.Sort != "newest" && f.Sort != "vocabulary")) {
		e["sort"] = "Pengurutan tidak valid."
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
	if in.Title == "" || utf8.RuneCountInString(in.Title) > 160 {
		e["title"] = "Nama topik wajib diisi, maksimal 160 karakter."
	}
	if in.Description == "" || utf8.RuneCountInString(in.Description) > 200 {
		e["description"] = "Deskripsi wajib diisi, maksimal 200 karakter."
	}
	if !validLevel(in.Level) {
		e["level"] = "Pilih level N5 sampai N1."
	}
	if in.Category != "Dasar" && in.Category != "Populer" && in.Category != "Pemula" {
		e["category"] = "Label topik tidak valid."
	}
	if in.OrderIndex < 1 || in.OrderIndex > math.MaxInt32 {
		e["order_index"] = "Urutan harus antara 1 dan 2147483647."
	}
	if in.CoverMediaID == uuid.Nil {
		e["cover_media_id"] = "Cover wajib diunggah."
	}
	if update && in.Version < 1 {
		e["version"] = "Versi topik wajib dikirim."
	}
	if len(in.Vocabulary) == 0 {
		e["vocabulary"] = "Tambahkan minimal satu kosakata."
	}
	seen := map[uuid.UUID]bool{}
	for i := range in.Vocabulary {
		w := &in.Vocabulary[i]
		prefix := fmt.Sprintf("vocabulary.%d.", i)
		if w.ID != nil {
			if *w.ID == uuid.Nil || seen[*w.ID] || !update {
				e[prefix+"id"] = "ID kosakata tidak valid atau duplikat; kosongkan ID untuk kosakata baru."
			}
			seen[*w.ID] = true
		}
		w.WordFields.validate(prefix, e)
	}
	if len(e) > 0 {
		return e
	}
	return nil
}

func (w *WordFields) validate(prefix string, e FieldErrors) {
	required := map[string]*string{"kanji": &w.Kanji, "hiragana": &w.Hiragana, "romaji": &w.Romaji, "translation": &w.Translation, "example.japanese": &w.Example.Japanese, "example.indonesian": &w.Example.Indonesian}
	for key, value := range required {
		*value = strings.TrimSpace(*value)
		if *value == "" {
			e[prefix+key] = "Kolom ini wajib diisi."
		}
	}
	w.Type = VocabularyType(strings.TrimSpace(string(w.Type)))
	if w.Type == "" {
		w.Type = TypeOther
	}
	if !w.Type.Valid() {
		e[prefix+"type"] = "Jenis kata tidak valid."
	}
	if len(w.Furigana) == 0 {
		reading := w.Hiragana
		if w.Kanji == w.Hiragana {
			reading = ""
		}
		w.Furigana = []Furigana{{Text: w.Kanji, Reading: reading}}
	}
	var combined strings.Builder
	for _, part := range w.Furigana {
		combined.WriteString(part.Text)
		if strings.TrimSpace(part.Text) == "" {
			e[prefix+"furigana"] = "Teks segmen tidak boleh kosong."
		}
	}
	if combined.String() != w.Kanji {
		e[prefix+"furigana"] = "Gabungan teks segmen harus sama dengan kata Jepang."
	}
}
