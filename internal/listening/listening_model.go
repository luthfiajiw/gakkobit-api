package listening

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"strings"
	"time"
	"unicode/utf8"

	"nihon-no-hikari-api/pkg/contenthtml"
	"nihon-no-hikari-api/pkg/utils"

	"github.com/google/uuid"
)

const (
	MaxAudioBytes = 10 * 1024 * 1024 // 10 MiB MP3 limit
	MaxImageBytes = 2 * 1024 * 1024  // 2 MiB image limit
	MaxPauseMs    = 5000
	XPListening   = int16(2)
)

type ItemType string

const (
	ItemTypeKadai   ItemType = "kadai"
	ItemTypePoint   ItemType = "point"
	ItemTypeGaiyou  ItemType = "gaiyou"
	ItemTypeHatsuwa ItemType = "hatsuwa"
	ItemTypeSokuji  ItemType = "sokuji"
	ItemTypeTougou  ItemType = "tougou"
)

var ValidItemTypes = []ItemType{
	ItemTypeKadai, ItemTypePoint, ItemTypeGaiyou, ItemTypeHatsuwa, ItemTypeSokuji, ItemTypeTougou,
}

func (t ItemType) Valid() bool {
	for _, v := range ValidItemTypes {
		if t == v {
			return true
		}
	}
	return false
}

type AttemptMode string

const (
	AttemptModePractice   AttemptMode = "practice"
	AttemptModeSimulation AttemptMode = "simulation"
)

func (m AttemptMode) Valid() bool {
	return m == AttemptModePractice || m == AttemptModeSimulation
}

var CanonicalJLPTLevels = []string{"N5", "N4", "N3", "N2", "N1"}

var (
	ErrSetNotFound             = errors.New("set choukai tidak ditemukan")
	ErrItemNotFound            = errors.New("soal choukai tidak ditemukan")
	ErrAttemptNotFound         = errors.New("percobaan choukai tidak ditemukan")
	ErrConflict                = errors.New("set choukai telah berubah; muat ulang sebelum menyimpan")
	ErrAttemptAlreadySubmitted = errors.New("percobaan choukai sudah diselesaikan")
	ErrPracticeModeOnly        = errors.New("penilaian per soal hanya tersedia pada mode latihan (practice)")
	ErrLevelAccessRequired     = errors.New("akses level diperlukan untuk mengakses choukai ini")
	ErrServiceUnavailable      = errors.New("layanan render audio atau penyimpanan media belum dikonfigurasi")
	ErrUpstreamFailure         = errors.New("layanan render audio atau penyimpanan media gagal")
	ErrTooLarge                = errors.New("ukuran file melebihi batas")
)

type LevelAccessChecker interface {
	CanAccessLevel(ctx context.Context, userID, levelID uuid.UUID) (bool, error)
}

type AllowAllLevelAccess struct{}

func (AllowAllLevelAccess) CanAccessLevel(context.Context, uuid.UUID, uuid.UUID) (bool, error) {
	return true, nil
}

type MistakeRecorder interface {
	RecordListeningAnswer(ctx context.Context, userID, itemID uuid.UUID, levelCode string, itemType ItemType, isCorrect bool) error
}

type MediaStorage interface {
	Enabled() bool
	Upload(ctx context.Context, bucket, path, mime string, body io.Reader) error
	PublicURL(bucket, path string) string
}

type FieldErrors map[string]string

func (e FieldErrors) Error() string { return "periksa kembali kolom yang ditandai" }

type Furigana struct {
	Text    string `json:"text"`
	Reading string `json:"reading,omitempty"`
}

type VoiceInfo struct {
	Name        string `json:"name"`
	Gender      string `json:"gender"`
	Label       string `json:"label"`
	Description string `json:"description"`
}

type ScriptTurn struct {
	Speaker  string     `json:"speaker"`
	Voice    string     `json:"voice"`
	Text     string     `json:"text"`
	Furigana []Furigana `json:"furigana"`
	PauseMs  int        `json:"pause_ms"`
}

type StoredOption struct {
	Index        int        `json:"index"`
	Label        string     `json:"label,omitempty"`
	ImageMediaID *uuid.UUID `json:"image_media_id,omitempty"`
	ScriptText   string     `json:"script_text,omitempty"`
	Voice        string     `json:"voice,omitempty"`
	ScriptHash   string     `json:"script_hash,omitempty"`
	AudioMediaID *uuid.UUID `json:"audio_media_id,omitempty"`
}

type AdminOption struct {
	StoredOption
	ImageURL string `json:"image_url,omitempty"`
	AudioURL string `json:"audio_url,omitempty"`
}

type StudentOption struct {
	Index    int    `json:"index"`
	Label    string `json:"label,omitempty"`
	ImageURL string `json:"image_url,omitempty"`
	AudioURL string `json:"audio_url,omitempty"`
}

type Media struct {
	ID         uuid.UUID `json:"id"`
	Kind       string    `json:"kind"`
	URL        string    `json:"url"`
	MIMEType   string    `json:"mime_type"`
	SizeBytes  int64     `json:"size_bytes"`
	Bucket     string    `json:"-"`
	ObjectPath string    `json:"-"`
	UploadedBy uuid.UUID `json:"-"`
	Status     string    `json:"-"`
}

type StudentSetSummary struct {
	ID             uuid.UUID `json:"id"`
	Title          string    `json:"title"`
	Description    string    `json:"description"`
	Level          string    `json:"level"`
	ItemType       ItemType  `json:"item_type"`
	OrderIndex     int       `json:"order_index"`
	ItemCount      int       `json:"item_count"`
	BestScore      *float64  `json:"best_score"`
	AttemptsCount  int       `json:"attempts_count"`
	CompletedToday bool      `json:"completed_today"`
	levelID        uuid.UUID
}

type StudentSetOverview struct {
	StudentSetSummary
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

type StudentAttemptItem struct {
	ID                uuid.UUID       `json:"id"`
	ItemType          ItemType        `json:"item_type"`
	OrderIndex        int             `json:"order_index"`
	PromptText        string          `json:"prompt_text"`
	QuestionPosition  string          `json:"question_position"`
	AudioURL          string          `json:"audio_url,omitempty"`
	SituationImageURL string          `json:"situation_image_url,omitempty"`
	Options           []StudentOption `json:"options"`
	SelectedIndex     *int16          `json:"selected_index,omitempty"`
}

type AttemptStartData struct {
	AttemptID uuid.UUID            `json:"attempt_id"`
	SetID     uuid.UUID            `json:"set_id"`
	Title     string               `json:"title"`
	Level     string               `json:"level"`
	ItemType  ItemType             `json:"item_type"`
	Mode      AttemptMode          `json:"mode"`
	StartedAt time.Time            `json:"started_at"`
	Items     []StudentAttemptItem `json:"items"`
}

type PracticeAnswerData struct {
	ItemID          uuid.UUID    `json:"item_id"`
	SelectedIndex   int16        `json:"selected_index"`
	IsCorrect       bool         `json:"is_correct"`
	CorrectIndex    int16        `json:"correct_index"`
	Script          []ScriptTurn `json:"script"`
	ExplanationHTML string       `json:"explanation_html"`
}

type AttemptReviewItem struct {
	ID                uuid.UUID       `json:"id"`
	ItemType          ItemType        `json:"item_type"`
	OrderIndex        int             `json:"order_index"`
	PromptText        string          `json:"prompt_text"`
	QuestionPosition  string          `json:"question_position"`
	AudioURL          string          `json:"audio_url,omitempty"`
	SituationImageURL string          `json:"situation_image_url,omitempty"`
	Options           []StudentOption `json:"options"`
	SelectedIndex     *int16          `json:"selected_index"`
	IsCorrect         bool            `json:"is_correct"`
	CorrectIndex      int16           `json:"correct_index"`
	Script            []ScriptTurn    `json:"script"`
	ExplanationHTML   string          `json:"explanation_html"`
}

type SubmitAttemptData struct {
	AttemptID     uuid.UUID           `json:"attempt_id"`
	SetID         uuid.UUID           `json:"set_id"`
	Mode          AttemptMode         `json:"mode"`
	TotalItems    int                 `json:"total_items"`
	CorrectCount  int                 `json:"correct_count"`
	ScorePercent  float64             `json:"score_percent"`
	StartedAt     time.Time           `json:"started_at"`
	SubmittedAt   time.Time           `json:"submitted_at"`
	Items         []AttemptReviewItem `json:"items"`
	XPAwarded     int16               `json:"xp_awarded"`
	TodayXP       int                 `json:"today_xp"`
	DailyXPGoal   int                 `json:"daily_xp_goal"`
	CurrentStreak int                 `json:"current_streak"`
}

type AttemptDetailData struct {
	AttemptID    uuid.UUID            `json:"attempt_id"`
	SetID        uuid.UUID            `json:"set_id"`
	Title        string               `json:"title"`
	Level        string               `json:"level"`
	ItemType     ItemType             `json:"item_type"`
	Mode         AttemptMode          `json:"mode"`
	TotalItems   int                  `json:"total_items"`
	CorrectCount int                  `json:"correct_count"`
	ScorePercent float64              `json:"score_percent"`
	StartedAt    time.Time            `json:"started_at"`
	SubmittedAt  *time.Time           `json:"submitted_at"`
	Items        []StudentAttemptItem `json:"items,omitempty"`
	ReviewItems  []AttemptReviewItem  `json:"review_items,omitempty"`
}

type AdminSetSummary struct {
	ID          uuid.UUID `json:"id"`
	Title       string    `json:"title"`
	Description string    `json:"description"`
	Level       string    `json:"level"`
	LevelID     uuid.UUID `json:"level_id"`
	ItemType    ItemType  `json:"item_type"`
	OrderIndex  int       `json:"order_index"`
	ItemCount   int       `json:"item_count"`
	IsPublished bool      `json:"is_published"`
	Version     int       `json:"version"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

type AdminItem struct {
	ID                    uuid.UUID     `json:"id"`
	ItemType              ItemType      `json:"item_type"`
	OrderIndex            int           `json:"order_index"`
	PromptText            string        `json:"prompt_text"`
	QuestionPosition      string        `json:"question_position"`
	Script                []ScriptTurn  `json:"script"`
	ScriptHash            string        `json:"script_hash"`
	AudioMediaID          *uuid.UUID    `json:"audio_media_id,omitempty"`
	AudioURL              string        `json:"audio_url,omitempty"`
	SituationImageMediaID *uuid.UUID    `json:"situation_image_media_id,omitempty"`
	SituationImageURL     string        `json:"situation_image_url,omitempty"`
	Options               []AdminOption `json:"options"`
	CorrectIndex          int16         `json:"correct_index"`
	ExplanationHTML       string        `json:"explanation_html"`
	CreatedAt             time.Time     `json:"created_at"`
	UpdatedAt             time.Time     `json:"updated_at"`
}

type AdminSetDetail struct {
	AdminSetSummary
	Items []AdminItem `json:"items"`
}

type RenderAudioData struct {
	Set           AdminSetDetail `json:"set"`
	RenderedCount int            `json:"rendered_count"`
	SkippedCount  int            `json:"skipped_count"`
}

// Request models

type SetFilter struct {
	Level      string
	Type       string
	Status     string
	Search     string
	Pagination utils.PaginationParams
}

type StartAttemptRequest struct {
	Mode AttemptMode `json:"mode"`
}

type AnswerItemRequest struct {
	ItemID        uuid.UUID `json:"item_id"`
	SelectedIndex int16     `json:"selected_index"`
}

type SubmitAttemptRequest struct {
	Answers []AnswerItemRequest `json:"answers"`
}

type OptionInput struct {
	Index        int        `json:"index"`
	Label        string     `json:"label,omitempty"`
	ImageMediaID *uuid.UUID `json:"image_media_id,omitempty"`
	ScriptText   string     `json:"script_text,omitempty"`
	Voice        string     `json:"voice,omitempty"`
}

type ItemInput struct {
	ID                    *uuid.UUID    `json:"id,omitempty"`
	ItemType              ItemType      `json:"item_type,omitempty"`
	OrderIndex            int           `json:"order_index,omitempty"`
	PromptText            string        `json:"prompt_text"`
	QuestionPosition      string        `json:"question_position"`
	Script                []ScriptTurn  `json:"script"`
	SituationImageMediaID *uuid.UUID    `json:"situation_image_media_id,omitempty"`
	Options               []OptionInput `json:"options"`
	CorrectIndex          int16         `json:"correct_index"`
	ExplanationHTML       string        `json:"explanation_html"`
}

type SetInput struct {
	Title       string      `json:"title"`
	Description string      `json:"description"`
	Level       string      `json:"level"`
	LevelID     *uuid.UUID  `json:"level_id,omitempty"`
	ItemType    ItemType    `json:"item_type"`
	OrderIndex  int         `json:"order_index"`
	IsPublished bool        `json:"is_published"`
	Version     int         `json:"version,omitempty"`
	Items       []ItemInput `json:"items"`
}

// Internal storage structs

type StoredItem struct {
	ID                    uuid.UUID
	ItemType              ItemType
	OrderIndex            int
	PromptText            string
	QuestionPosition      string
	Script                []ScriptTurn
	ScriptHash            string
	AudioMediaID          *uuid.UUID
	SituationImageMediaID *uuid.UUID
	Options               []StoredOption
	CorrectIndex          int16
	ExplanationHTML       string
	CreatedAt             time.Time
	UpdatedAt             time.Time
}

type AttemptRow struct {
	ID           uuid.UUID
	UserID       uuid.UUID
	SetID        uuid.UUID
	LevelID      uuid.UUID
	SetTitle     string
	SetLevel     string
	SetItemType  ItemType
	Mode         AttemptMode
	TotalItems   int
	CorrectCount int
	ScorePercent float64
	StartedAt    time.Time
	SubmittedAt  *time.Time
}

type AnswerRow struct {
	ItemID        uuid.UUID
	SelectedIndex int16
	IsCorrect     bool
}

type MediaRef struct {
	ID         uuid.UUID
	Kind       string
	Bucket     string
	ObjectPath string
}

// Response envelopes

type StudentSetsResponse struct {
	Success bool                  `json:"success" example:"true"`
	Data    []StudentSetSummary   `json:"data"`
	Meta    *utils.PaginationMeta `json:"meta,omitempty"`
}

type StudentSetOverviewResponse struct {
	Success bool               `json:"success" example:"true"`
	Data    StudentSetOverview `json:"data"`
}

type AttemptStartResponse struct {
	Success bool             `json:"success" example:"true"`
	Data    AttemptStartData `json:"data"`
}

type PracticeAnswerResponse struct {
	Success bool               `json:"success" example:"true"`
	Data    PracticeAnswerData `json:"data"`
}

type SubmitAttemptResponse struct {
	Success bool              `json:"success" example:"true"`
	Data    SubmitAttemptData `json:"data"`
}

type AttemptDetailResponse struct {
	Success bool              `json:"success" example:"true"`
	Data    AttemptDetailData `json:"data"`
}

type VoicesResponse struct {
	Success bool        `json:"success" example:"true"`
	Data    []VoiceInfo `json:"data"`
}

type MediaResponse struct {
	Success bool  `json:"success" example:"true"`
	Data    Media `json:"data"`
}

type AdminSetsResponse struct {
	Success bool                  `json:"success" example:"true"`
	Data    []AdminSetSummary     `json:"data"`
	Meta    *utils.PaginationMeta `json:"meta,omitempty"`
}

type AdminSetDetailResponse struct {
	Success bool           `json:"success" example:"true"`
	Data    AdminSetDetail `json:"data"`
}

type RenderAudioResponse struct {
	Success bool            `json:"success" example:"true"`
	Data    RenderAudioData `json:"data"`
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

func (f *SetFilter) Validate(admin bool) error {
	e := FieldErrors{}
	f.Level = strings.ToUpper(strings.TrimSpace(f.Level))
	if f.Level != "" && !validLevel(f.Level) {
		e["level"] = "Level harus salah satu dari N5, N4, N3, N2, atau N1."
	}
	f.Type = strings.ToLower(strings.TrimSpace(f.Type))
	if f.Type != "" && !ItemType(f.Type).Valid() {
		e["type"] = "Tipe soal choukai tidak valid."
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

func (in *SetInput) Validate(update bool) error {
	e := FieldErrors{}
	in.Title = strings.TrimSpace(in.Title)
	in.Description = strings.TrimSpace(in.Description)
	in.Level = strings.ToUpper(strings.TrimSpace(in.Level))
	in.ItemType = ItemType(strings.ToLower(strings.TrimSpace(string(in.ItemType))))

	if in.Title == "" || utf8.RuneCountInString(in.Title) > 160 {
		e["title"] = "Judul set choukai wajib diisi, maksimal 160 karakter."
	}
	if utf8.RuneCountInString(in.Description) > 500 {
		e["description"] = "Deskripsi maksimal 500 karakter."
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
	if !in.ItemType.Valid() {
		e["item_type"] = "Tipe choukai harus salah satu dari kadai, point, gaiyou, hatsuwa, sokuji, atau tougou."
	}
	if in.OrderIndex < 1 || in.OrderIndex > math.MaxInt32 {
		e["order_index"] = "Urutan harus antara 1 dan 2147483647."
	}
	if update && in.Version < 1 {
		e["version"] = "Versi set wajib dikirim."
	}
	if in.IsPublished && len(in.Items) == 0 {
		e["items"] = "Set choukai harus memiliki minimal 1 soal sebelum dipublikasikan."
	}

	if in.Items == nil {
		in.Items = make([]ItemInput, 0)
	}
	seenIDs := make(map[uuid.UUID]bool)
	for i := range in.Items {
		item := &in.Items[i]
		prefix := fmt.Sprintf("items.%d.", i)
		if item.ID != nil {
			if *item.ID == uuid.Nil || seenIDs[*item.ID] || !update {
				e[prefix+"id"] = "ID soal tidak valid atau duplikat."
			}
			seenIDs[*item.ID] = true
		}
		if item.ItemType == "" {
			item.ItemType = in.ItemType
		} else {
			item.ItemType = ItemType(strings.ToLower(strings.TrimSpace(string(item.ItemType))))
			if !item.ItemType.Valid() {
				e[prefix+"item_type"] = "Tipe soal tidak valid."
			}
		}
		item.PromptText = strings.TrimSpace(item.PromptText)
		if item.PromptText == "" {
			e[prefix+"prompt_text"] = "Pertanyaan soal wajib diisi."
		}
		item.QuestionPosition = strings.ToLower(strings.TrimSpace(item.QuestionPosition))
		if item.QuestionPosition == "" {
			item.QuestionPosition = "after"
		}
		if item.QuestionPosition != "before" && item.QuestionPosition != "after" && item.QuestionPosition != "both" {
			e[prefix+"question_position"] = "question_position harus before, after, atau both."
		}
		if item.SituationImageMediaID != nil && *item.SituationImageMediaID == uuid.Nil {
			e[prefix+"situation_image_media_id"] = "UUID gambar situasi tidak valid."
		}
		if len(item.Script) == 0 {
			e[prefix+"script"] = "Naskah audio (script) wajib memiliki minimal 1 giliran bicara."
		}
		for j := range item.Script {
			turn := &item.Script[j]
			tPrefix := fmt.Sprintf("%sscript.%d.", prefix, j)
			turn.Speaker = strings.TrimSpace(turn.Speaker)
			turn.Voice = strings.TrimSpace(turn.Voice)
			turn.Text = strings.TrimSpace(turn.Text)
			if turn.Speaker == "" {
				turn.Speaker = "Narator"
			}
			if !IsValidVoice(turn.Voice) {
				e[tPrefix+"voice"] = "Suara Azure TTS Jepang tidak didukung."
			}
			if turn.Text == "" {
				e[tPrefix+"text"] = "Teks giliran bicara wajib diisi."
			}
			if turn.PauseMs < 0 || turn.PauseMs > MaxPauseMs {
				e[tPrefix+"pause_ms"] = "pause_ms harus antara 0 sampai 5000."
			}
			if turn.Furigana == nil {
				turn.Furigana = make([]Furigana, 0)
			}
		}

		if len(item.Options) < 2 || len(item.Options) > 6 {
			e[prefix+"options"] = "Setiap soal harus memiliki antara 2 sampai 6 pilihan jawaban."
		}
		for j := range item.Options {
			opt := &item.Options[j]
			oPrefix := fmt.Sprintf("%soptions.%d.", prefix, j)
			opt.Index = j
			opt.Label = strings.TrimSpace(opt.Label)
			opt.ScriptText = strings.TrimSpace(opt.ScriptText)
			opt.Voice = strings.TrimSpace(opt.Voice)
			if opt.ImageMediaID != nil && *opt.ImageMediaID == uuid.Nil {
				e[oPrefix+"image_media_id"] = "UUID gambar opsi tidak valid."
			}
			if opt.Label == "" && opt.ImageMediaID == nil && opt.ScriptText == "" {
				e[oPrefix+"label"] = "Opsi harus memiliki label, image_media_id, atau script_text."
			}
			if opt.ScriptText != "" {
				if opt.Voice == "" {
					opt.Voice = DefaultVoiceName
				}
				if !IsValidVoice(opt.Voice) {
					e[oPrefix+"voice"] = "Suara Azure TTS opsi tidak didukung."
				}
			}
		}
		if int(item.CorrectIndex) < 0 || int(item.CorrectIndex) >= len(item.Options) {
			e[prefix+"correct_index"] = "correct_index di luar jumlah pilihan jawaban."
		}
		item.ExplanationHTML = strings.TrimSpace(contenthtml.HTML(item.ExplanationHTML))
		item.OrderIndex = i + 1
	}

	if len(e) > 0 {
		return e
	}
	return nil
}
