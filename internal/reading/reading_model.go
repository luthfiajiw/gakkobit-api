package reading

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"
	"unicode/utf8"

	"nihon-no-hikari-api/pkg/utils"

	"github.com/google/uuid"
)

var CanonicalJLPTLevels = []string{"N5", "N4", "N3", "N2", "N1"}

var (
	ErrNotFound            = errors.New("bacaan dokkai tidak ditemukan")
	ErrConflict            = errors.New("bacaan telah berubah; muat ulang sebelum menyimpan")
	ErrLevelAccessRequired = errors.New("akses level diperlukan untuk membaca teks ini")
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

type AnnotatedToken struct {
	Surface      string     `json:"surface"`
	Reading      string     `json:"reading,omitempty"`
	Base         string     `json:"base"`
	POS          string     `json:"pos"`
	GlossID      string     `json:"gloss_id"`
	VocabularyID *uuid.UUID `json:"vocabulary_id,omitempty"`
}

type Sentence struct {
	Text   string           `json:"text"`
	Tokens []AnnotatedToken `json:"tokens"`
}

type Paragraph struct {
	Index     int        `json:"index"`
	Sentences []Sentence `json:"sentences"`
}

type TokenOverride struct {
	Paragraph int     `json:"paragraph"`
	Sentence  int     `json:"sentence"`
	Token     int     `json:"token"`
	Reading   *string `json:"reading,omitempty"`
	GlossID   *string `json:"gloss_id,omitempty"`
}

type Annotation struct {
	Paragraphs []Paragraph `json:"paragraphs"`
}

// StoredAnnotation persists overrides alongside paragraphs in readings.annotation JSONB
// so admin edits survive re-tokenization while body_raw is unchanged.
type StoredAnnotation struct {
	Paragraphs []Paragraph     `json:"paragraphs"`
	Overrides  []TokenOverride `json:"overrides,omitempty"`
}

type GlossMatch struct {
	GlossID      string
	VocabularyID *uuid.UUID
}

type QuestionOption struct {
	Label string `json:"label"`
}

type ReadingQuestion struct {
	ID           uuid.UUID        `json:"id"`
	PromptText   string           `json:"prompt_text"`
	Options      []QuestionOption `json:"options"`
	CorrectIndex int16            `json:"correct_index"`
	Explanation  string           `json:"explanation"`
	OrderIndex   int              `json:"order_index"`
}

type ReadingSummary struct {
	ID             uuid.UUID `json:"id"`
	Title          string    `json:"title"`
	Level          string    `json:"level"`
	OrderIndex     int       `json:"order_index"`
	CharCount      int       `json:"char_count"`
	ParagraphCount int       `json:"paragraph_count"`
	QuestionCount  int       `json:"question_count"`
	CompletedEver  bool      `json:"completed_ever"`
	CompletedToday bool      `json:"completed_today"`
	levelID        uuid.UUID
}

type ReadingDetail struct {
	ID             uuid.UUID         `json:"id"`
	Title          string            `json:"title"`
	Level          string            `json:"level"`
	OrderIndex     int               `json:"order_index"`
	BodyRaw        string            `json:"body_raw"`
	CharCount      int               `json:"char_count"`
	Annotation     Annotation        `json:"annotation"`
	Translations   []string          `json:"translations"`
	Questions      []ReadingQuestion `json:"questions"`
	CompletedEver  bool              `json:"completed_ever"`
	CompletedToday bool              `json:"completed_today"`
	CreatedAt      time.Time         `json:"created_at"`
	UpdatedAt      time.Time         `json:"updated_at"`
}

type MistakeRecorder interface {
	RecordReadingAnswer(ctx context.Context, userID, questionID uuid.UUID, levelCode string, isCorrect bool) error
}

type CheckAnswerInput struct {
	QuestionID    uuid.UUID `json:"question_id"`
	SelectedIndex int16     `json:"selected_index"`
}

type CheckAnswersRequest struct {
	Answers      []CheckAnswerInput `json:"answers"`
	CompletionID *uuid.UUID         `json:"completion_id,omitempty"`
}

type CheckAnswerResult struct {
	QuestionID    uuid.UUID `json:"question_id"`
	SelectedIndex int16     `json:"selected_index"`
	IsCorrect     bool      `json:"is_correct"`
	CorrectIndex  int16     `json:"correct_index"`
	Explanation   string    `json:"explanation"`
}

type CheckAnswersData struct {
	ReadingID    uuid.UUID           `json:"reading_id"`
	Total        int                 `json:"total"`
	CorrectCount int                 `json:"correct_count"`
	Results      []CheckAnswerResult `json:"results"`
}

type CheckAnswersResponse struct {
	Success bool             `json:"success"`
	Data    CheckAnswersData `json:"data"`
}

type AdminReadingSummary struct {
	ID             uuid.UUID `json:"id"`
	Title          string    `json:"title"`
	Level          string    `json:"level"`
	LevelID        uuid.UUID `json:"level_id"`
	OrderIndex     int       `json:"order_index"`
	CharCount      int       `json:"char_count"`
	ParagraphCount int       `json:"paragraph_count"`
	QuestionCount  int       `json:"question_count"`
	IsPublished    bool      `json:"is_published"`
	Version        int       `json:"version"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
}

type AdminReadingDetail struct {
	AdminReadingSummary
	BodyRaw        string            `json:"body_raw"`
	Annotation     Annotation        `json:"annotation"`
	TokenOverrides []TokenOverride   `json:"token_overrides"`
	Translations   []string          `json:"translations"`
	Questions      []ReadingQuestion `json:"questions"`
}

type PreviewData struct {
	Annotation     Annotation      `json:"annotation"`
	TokenOverrides []TokenOverride `json:"token_overrides"`
	CharCount      int             `json:"char_count"`
	ParagraphCount int             `json:"paragraph_count"`
}

type Filter struct {
	Level      string
	Status     string
	Search     string
	Pagination utils.PaginationParams
}

type PreviewInput struct {
	BodyRaw        string          `json:"body_raw"`
	TokenOverrides []TokenOverride `json:"token_overrides,omitempty"`
}

type QuestionInput struct {
	PromptText   string           `json:"prompt_text"`
	Options      []QuestionOption `json:"options"`
	CorrectIndex int16            `json:"correct_index"`
	Explanation  string           `json:"explanation"`
	OrderIndex   int              `json:"order_index,omitempty"`
}

type ReadingInput struct {
	Title          string          `json:"title"`
	Level          string          `json:"level"`
	LevelID        *uuid.UUID      `json:"level_id,omitempty"`
	OrderIndex     int             `json:"order_index"`
	BodyRaw        string          `json:"body_raw"`
	Translations   []string        `json:"translations"`
	TokenOverrides []TokenOverride `json:"token_overrides"`
	Questions      []QuestionInput `json:"questions"`
	IsPublished    bool            `json:"is_published"`
	Version        int             `json:"version,omitempty"`
}

type ReadingsResponse struct {
	Success bool                  `json:"success" example:"true"`
	Data    []ReadingSummary      `json:"data"`
	Meta    *utils.PaginationMeta `json:"meta,omitempty"`
}

type ReadingDetailResponse struct {
	Success bool          `json:"success" example:"true"`
	Data    ReadingDetail `json:"data"`
}

type AdminReadingsResponse struct {
	Success bool                  `json:"success" example:"true"`
	Data    []AdminReadingSummary `json:"data"`
	Meta    *utils.PaginationMeta `json:"meta,omitempty"`
}

type AdminReadingDetailResponse struct {
	Success bool               `json:"success" example:"true"`
	Data    AdminReadingDetail `json:"data"`
}

type PreviewResponse struct {
	Success bool        `json:"success" example:"true"`
	Data    PreviewData `json:"data"`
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

func validateOverrides(overrides []TokenOverride, e FieldErrors) {
	for i := range overrides {
		ov := &overrides[i]
		prefix := fmt.Sprintf("token_overrides.%d.", i)
		if ov.Paragraph < 0 || ov.Sentence < 0 || ov.Token < 0 {
			e[prefix+"index"] = "Indeks paragraph, sentence, dan token tidak boleh negatif."
		}
		if ov.Reading == nil && ov.GlossID == nil {
			e[prefix+"value"] = "Override harus menyertakan reading atau gloss_id."
		}
		if ov.Reading != nil {
			v := strings.TrimSpace(*ov.Reading)
			ov.Reading = &v
		}
		if ov.GlossID != nil {
			v := strings.TrimSpace(*ov.GlossID)
			ov.GlossID = &v
		}
	}
}

func (in *PreviewInput) Validate() error {
	e := FieldErrors{}
	in.BodyRaw = strings.TrimSpace(in.BodyRaw)
	if in.BodyRaw == "" {
		e["body_raw"] = "Teks bacaan wajib diisi."
	}
	if utf8.RuneCountInString(in.BodyRaw) > 20000 {
		e["body_raw"] = "Teks bacaan maksimal 20.000 karakter."
	}
	validateOverrides(in.TokenOverrides, e)
	if len(e) > 0 {
		return e
	}
	return nil
}

func (in *ReadingInput) Validate(update bool) error {
	e := FieldErrors{}
	in.Title = strings.TrimSpace(in.Title)
	in.Level = strings.ToUpper(strings.TrimSpace(in.Level))
	in.BodyRaw = strings.TrimSpace(in.BodyRaw)

	if in.Title == "" || utf8.RuneCountInString(in.Title) > 160 {
		e["title"] = "Judul bacaan wajib diisi, maksimal 160 karakter."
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
	if in.BodyRaw == "" {
		e["body_raw"] = "Teks bacaan wajib diisi."
	} else if utf8.RuneCountInString(in.BodyRaw) > 20000 {
		e["body_raw"] = "Teks bacaan maksimal 20.000 karakter."
	}
	if update && in.Version < 1 {
		e["version"] = "Versi bacaan wajib dikirim."
	}

	if in.Translations == nil {
		in.Translations = make([]string, 0)
	}
	for i := range in.Translations {
		in.Translations[i] = strings.TrimSpace(in.Translations[i])
	}

	validateOverrides(in.TokenOverrides, e)

	if in.Questions == nil {
		in.Questions = make([]QuestionInput, 0)
	}
	for i := range in.Questions {
		q := &in.Questions[i]
		prefix := fmt.Sprintf("questions.%d.", i)
		q.PromptText = strings.TrimSpace(q.PromptText)
		q.Explanation = strings.TrimSpace(q.Explanation)
		if q.PromptText == "" {
			e[prefix+"prompt_text"] = "Pertanyaan wajib diisi."
		}
		if len(q.Options) < 2 || len(q.Options) > 6 {
			e[prefix+"options"] = "Setiap soal harus memiliki antara 2 sampai 6 pilihan jawaban."
		}
		for j := range q.Options {
			q.Options[j].Label = strings.TrimSpace(q.Options[j].Label)
			if q.Options[j].Label == "" {
				e[prefix+"options"] = "Teks pilihan jawaban tidak boleh kosong."
				break
			}
		}
		if int(q.CorrectIndex) < 0 || int(q.CorrectIndex) >= len(q.Options) {
			e[prefix+"correct_index"] = "correct_index di luar jumlah pilihan jawaban."
		}
		q.OrderIndex = i + 1
	}

	if len(e) > 0 {
		return e
	}
	return nil
}
