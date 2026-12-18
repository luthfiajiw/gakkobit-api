package jlpt

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"nihon-no-hikari-api/internal/listening"
	"nihon-no-hikari-api/pkg/contenthtml"
	"nihon-no-hikari-api/pkg/utils"

	"github.com/google/uuid"
)

const (
	MaxAudioBytes       = listening.MaxAudioBytes
	MaxImageBytes       = listening.MaxImageBytes
	DefaultAudioPause   = 10
	MaxAudioPause       = 60
	AttemptResumeWindow = 24 * time.Hour
	XPJLPTMockAttempt   = int16(10)
)

type AttemptStatus string

const (
	AttemptStatusInProgress AttemptStatus = "in_progress"
	AttemptStatusSubmitted  AttemptStatus = "submitted"
	AttemptStatusExpired    AttemptStatus = "expired"
)

type SessionAttemptStatus string

const (
	SessionStatusNotStarted SessionAttemptStatus = "not_started"
	SessionStatusInProgress SessionAttemptStatus = "in_progress"
	SessionStatusSubmitted  SessionAttemptStatus = "submitted"
	SessionStatusExpired    SessionAttemptStatus = "expired"
)

var (
	ErrNotFound                  = errors.New("data JLPT tidak ditemukan")
	ErrConflict                  = errors.New("konflik data JLPT; muat ulang sebelum menyimpan")
	ErrLevelAccessRequired       = errors.New("akses level diperlukan untuk mengerjakan paket simulasi ini")
	ErrSessionLocked             = errors.New("sesi ini sudah ditutup dan tidak dapat dibuka kembali")
	ErrSessionExpired            = errors.New("waktu sesi telah habis")
	ErrAttemptExpired            = errors.New("batas waktu lanjut simulasi (24 jam) telah habis")
	ErrPreviousSessionIncomplete = errors.New("selesaikan sesi sebelumnya terlebih dahulu")
	ErrServiceUnavailable        = errors.New("layanan render audio atau penyimpanan media belum dikonfigurasi")
	ErrUpstreamFailure           = errors.New("layanan render audio atau penyimpanan media gagal")
	ErrTooLarge                  = errors.New("ukuran file melebihi batas")
)

type FieldErrors map[string]string

func (e FieldErrors) Error() string { return "periksa kembali kolom yang ditandai" }

type LevelAccessChecker interface {
	CanAccessLevel(ctx context.Context, userID, levelID uuid.UUID) (bool, error)
}

type AllowAllLevelAccess struct{}

func (AllowAllLevelAccess) CanAccessLevel(context.Context, uuid.UUID, uuid.UUID) (bool, error) {
	return true, nil
}

type NarabekaeSlots struct {
	Prefix   string `json:"prefix"`
	Suffix   string `json:"suffix"`
	StarSlot int    `json:"star_slot"`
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

type MediaRef struct {
	ID         uuid.UUID
	Kind       string
	Bucket     string
	ObjectPath string
	MIMEType   string
	SizeBytes  int64
}

type Media struct {
	ID        uuid.UUID `json:"id"`
	Kind      string    `json:"kind"`
	URL       string    `json:"url"`
	MIMEType  string    `json:"mime_type"`
	SizeBytes int64     `json:"size_bytes"`
}

// --- Admin DTOs ---

type StimulusGroupFilter struct {
	Level      string
	Section    string
	Search     string
	Pagination utils.PaginationParams
}

type StimulusGroupInput struct {
	Level        string                 `json:"level"`
	Section      Section                `json:"section"`
	Title        string                 `json:"title"`
	ContentHTML  string                 `json:"content_html"`
	ImageMediaID *uuid.UUID             `json:"image_media_id"`
	AudioMediaID *uuid.UUID             `json:"audio_media_id"`
	AudioScript  []listening.ScriptTurn `json:"audio_script"`
}

type AdminStimulusGroup struct {
	ID              uuid.UUID              `json:"id"`
	Level           string                 `json:"level"`
	Section         Section                `json:"section"`
	Title           string                 `json:"title"`
	ContentHTML     string                 `json:"content_html"`
	ImageMediaID    *uuid.UUID             `json:"image_media_id,omitempty"`
	ImageURL        string                 `json:"image_url,omitempty"`
	AudioMediaID    *uuid.UUID             `json:"audio_media_id,omitempty"`
	AudioURL        string                 `json:"audio_url,omitempty"`
	AudioScript     []listening.ScriptTurn `json:"audio_script"`
	AudioScriptHash string                 `json:"audio_script_hash,omitempty"`
	CreatedAt       time.Time              `json:"created_at"`
	UpdatedAt       time.Time              `json:"updated_at"`
	levelID         uuid.UUID
}

type QuestionFilter struct {
	Level          string
	Section        string
	MondaiType     string
	Usage          string
	UnassignedMock bool
	Search         string
	Pagination     utils.PaginationParams
}

type QuestionOptionInput struct {
	Label        string     `json:"label"`
	ImageMediaID *uuid.UUID `json:"image_media_id"`
	ScriptText   string     `json:"script_text"`
	Voice        string     `json:"voice"`
	AudioMediaID *uuid.UUID `json:"audio_media_id"`
}

type QuestionInput struct {
	Level           string                 `json:"level"`
	Section         Section                `json:"section"`
	MondaiType      MondaiType             `json:"mondai_type"`
	Usage           QuestionUsage          `json:"usage"`
	StimulusGroupID *uuid.UUID             `json:"stimulus_group_id"`
	PromptText      string                 `json:"prompt_text"`
	PromptHTML      string                 `json:"prompt_html"`
	NarabekaeSlots  *NarabekaeSlots        `json:"narabekae_slots"`
	Options         []QuestionOptionInput  `json:"options"`
	CorrectIndex    int16                  `json:"correct_index"`
	ExplanationHTML string                 `json:"explanation_html"`
	PointsWeight    float64                `json:"points_weight"`
	AudioMediaID    *uuid.UUID             `json:"audio_media_id"`
	AudioScript     []listening.ScriptTurn `json:"audio_script"`
	AudioPauseSec   *int                   `json:"audio_pause_sec"`
	ImageMediaID    *uuid.UUID             `json:"image_media_id"`
	GrammarPointID  *uuid.UUID             `json:"grammar_point_id"`
	KanjiID         *uuid.UUID             `json:"kanji_id"`
	KotobaID        *uuid.UUID             `json:"kotoba_id"`
	IsActive        *bool                  `json:"is_active"`
	Version         int                    `json:"version,omitempty"`
}

type AdminQuestionSummary struct {
	ID                   uuid.UUID     `json:"id"`
	Level                string        `json:"level"`
	Section              Section       `json:"section"`
	MondaiType           MondaiType    `json:"mondai_type"`
	Usage                QuestionUsage `json:"usage"`
	StimulusGroupID      *uuid.UUID    `json:"stimulus_group_id,omitempty"`
	PromptText           string        `json:"prompt_text"`
	PointsWeight         float64       `json:"points_weight"`
	HasAudio             bool          `json:"has_audio"`
	IsActive             bool          `json:"is_active"`
	Version              int           `json:"version"`
	AssignedPackageID    *uuid.UUID    `json:"assigned_package_id,omitempty"`
	AssignedPackageTitle string        `json:"assigned_package_title,omitempty"`
	CreatedAt            time.Time     `json:"created_at"`
	UpdatedAt            time.Time     `json:"updated_at"`
}

type AdminQuestionDetail struct {
	ID                   uuid.UUID              `json:"id"`
	Level                string                 `json:"level"`
	Section              Section                `json:"section"`
	MondaiType           MondaiType             `json:"mondai_type"`
	Usage                QuestionUsage          `json:"usage"`
	StimulusGroupID      *uuid.UUID             `json:"stimulus_group_id,omitempty"`
	PromptText           string                 `json:"prompt_text"`
	PromptHTML           string                 `json:"prompt_html"`
	NarabekaeSlots       *NarabekaeSlots        `json:"narabekae_slots,omitempty"`
	Options              []AdminOption          `json:"options"`
	CorrectIndex         int16                  `json:"correct_index"`
	ExplanationHTML      string                 `json:"explanation_html"`
	PointsWeight         float64                `json:"points_weight"`
	AudioMediaID         *uuid.UUID             `json:"audio_media_id,omitempty"`
	AudioURL             string                 `json:"audio_url,omitempty"`
	AudioScript          []listening.ScriptTurn `json:"audio_script"`
	AudioScriptHash      string                 `json:"audio_script_hash,omitempty"`
	AudioPauseSec        int                    `json:"audio_pause_sec"`
	ImageMediaID         *uuid.UUID             `json:"image_media_id,omitempty"`
	ImageURL             string                 `json:"image_url,omitempty"`
	GrammarPointID       *uuid.UUID             `json:"grammar_point_id,omitempty"`
	KanjiID              *uuid.UUID             `json:"kanji_id,omitempty"`
	KotobaID             *uuid.UUID             `json:"kotoba_id,omitempty"`
	IsActive             bool                   `json:"is_active"`
	Version              int                    `json:"version"`
	AssignedPackageID    *uuid.UUID             `json:"assigned_package_id,omitempty"`
	AssignedPackageTitle string                 `json:"assigned_package_title,omitempty"`
	CreatedAt            time.Time              `json:"created_at"`
	UpdatedAt            time.Time              `json:"updated_at"`
	levelID              uuid.UUID
	storedOptions        []StoredOption
}

type RenderAudioResult struct {
	RenderedCount int    `json:"rendered_count"`
	CachedCount   int    `json:"cached_count"`
	AudioURL      string `json:"audio_url,omitempty"`
}

type PackageFilter struct {
	Level      string
	Search     string
	Pagination utils.PaginationParams
}

type CreatePackageInput struct {
	Level        string `json:"level"`
	Code         string `json:"code"`
	Title        string `json:"title"`
	Description  string `json:"description"`
	OrderIndex   int    `json:"order_index"`
	IsFreeTeaser bool   `json:"is_free_teaser"`
}

type PackageSessionQuestionInput struct {
	QuestionID   uuid.UUID `json:"question_id"`
	OrderIndex   int       `json:"order_index"`
	PointsWeight float64   `json:"points_weight"`
}

type PackageSessionUpdateInput struct {
	SessionCode TimedSessionCode              `json:"session_code"`
	Questions   []PackageSessionQuestionInput `json:"questions"`
}

type UpdatePackageInput struct {
	Title        string                      `json:"title"`
	Description  string                      `json:"description"`
	OrderIndex   int                         `json:"order_index"`
	IsFreeTeaser bool                        `json:"is_free_teaser"`
	Version      int                         `json:"version"`
	Sessions     []PackageSessionUpdateInput `json:"sessions"`
}

type PublishPackageInput struct {
	IsPublished bool `json:"is_published"`
}

type AdminPackageSummary struct {
	ID                   uuid.UUID `json:"id"`
	Code                 string    `json:"code"`
	Title                string    `json:"title"`
	Description          string    `json:"description"`
	Level                string    `json:"level"`
	OrderIndex           int       `json:"order_index"`
	IsFreeTeaser         bool      `json:"is_free_teaser"`
	IsPublished          bool      `json:"is_published"`
	TotalQuestions       int       `json:"total_questions"`
	TotalDurationMinutes int       `json:"total_duration_minutes"`
	Version              int       `json:"version"`
	CreatedAt            time.Time `json:"created_at"`
	UpdatedAt            time.Time `json:"updated_at"`
}

type AdminPackageSessionQuestion struct {
	QuestionID   uuid.UUID  `json:"question_id"`
	OrderIndex   int        `json:"order_index"`
	PointsWeight float64    `json:"points_weight"`
	Section      Section    `json:"section"`
	MondaiType   MondaiType `json:"mondai_type"`
	PromptText   string     `json:"prompt_text"`
	HasAudio     bool       `json:"has_audio"`
}

type AdminPackageSession struct {
	ID              uuid.UUID                     `json:"id"`
	SessionCode     TimedSessionCode              `json:"session_code"`
	Title           string                        `json:"title"`
	OrderIndex      int                           `json:"order_index"`
	DurationMinutes int                           `json:"duration_minutes"`
	Questions       []AdminPackageSessionQuestion `json:"questions"`
}

type AdminPackageDetail struct {
	AdminPackageSummary
	Sessions []AdminPackageSession `json:"sessions"`
	levelID  uuid.UUID
}

// --- Student DTOs ---

type StudentPackageSessionInfo struct {
	ID              uuid.UUID        `json:"id"`
	SessionCode     TimedSessionCode `json:"session_code"`
	Title           string           `json:"title"`
	OrderIndex      int              `json:"order_index"`
	DurationMinutes int              `json:"duration_minutes"`
	QuestionCount   int              `json:"question_count"`
}

type StudentPackageSummary struct {
	ID                    uuid.UUID                   `json:"id"`
	Code                  string                      `json:"code"`
	Title                 string                      `json:"title"`
	Description           string                      `json:"description"`
	Level                 string                      `json:"level"`
	OrderIndex            int                         `json:"order_index"`
	IsFree                bool                        `json:"is_free"`
	HasAccess             bool                        `json:"has_access"`
	TotalQuestions        int                         `json:"total_questions"`
	TotalDurationMinutes  int                         `json:"total_duration_minutes"`
	Sessions              []StudentPackageSessionInfo `json:"sessions"`
	AttemptsCount         int                         `json:"attempts_count"`
	BestEstimatedScore    *int                        `json:"best_estimated_score"`
	BestEstimatedPassed   *bool                       `json:"best_estimated_passed"`
	InProgressAttemptID   *uuid.UUID                  `json:"in_progress_attempt_id"`
	InProgressResumeUntil *time.Time                  `json:"in_progress_resume_until"`
	levelID               uuid.UUID
	isFreeTeaser          bool
}

type StudentAttemptHistoryItem struct {
	AttemptID           uuid.UUID     `json:"attempt_id"`
	AttemptNumber       int           `json:"attempt_number"`
	IsFirstAttempt      bool          `json:"is_first_attempt"`
	Status              AttemptStatus `json:"status"`
	EstimatedTotalScore int           `json:"estimated_total_score"`
	EstimatedPassed     bool          `json:"estimated_passed"`
	StartedAt           time.Time     `json:"started_at"`
	SubmittedAt         *time.Time    `json:"submitted_at"`
	ResumeUntil         time.Time     `json:"resume_until"`
}

type StudentPackageDetail struct {
	StudentPackageSummary
	Blueprint LevelBlueprint              `json:"blueprint"`
	Attempts  []StudentAttemptHistoryItem `json:"attempts"`
}

type SessionAttemptState struct {
	SessionAttemptID uuid.UUID            `json:"session_attempt_id"`
	PackageSessionID uuid.UUID            `json:"package_session_id"`
	SessionCode      TimedSessionCode     `json:"session_code"`
	Title            string               `json:"title"`
	OrderIndex       int                  `json:"order_index"`
	DurationMinutes  int                  `json:"duration_minutes"`
	QuestionCount    int                  `json:"question_count"`
	AnsweredCount    int                  `json:"answered_count"`
	Status           SessionAttemptStatus `json:"status"`
	StartedAt        *time.Time           `json:"started_at"`
	ExpiresAt        *time.Time           `json:"expires_at"`
	SubmittedAt      *time.Time           `json:"submitted_at"`
}

type AttemptState struct {
	AttemptID      uuid.UUID             `json:"attempt_id"`
	PackageID      uuid.UUID             `json:"package_id"`
	PackageTitle   string                `json:"package_title"`
	Level          string                `json:"level"`
	AttemptNumber  int                   `json:"attempt_number"`
	IsFirstAttempt bool                  `json:"is_first_attempt"`
	Status         AttemptStatus         `json:"status"`
	ServerNow      time.Time             `json:"server_now"`
	StartedAt      time.Time             `json:"started_at"`
	ResumeUntil    time.Time             `json:"resume_until"`
	SubmittedAt    *time.Time            `json:"submitted_at,omitempty"`
	Sessions       []SessionAttemptState `json:"sessions"`
}

type StudentStimulusGroup struct {
	ID          uuid.UUID `json:"id"`
	Title       string    `json:"title"`
	ContentHTML string    `json:"content_html"`
	ImageURL    string    `json:"image_url,omitempty"`
	AudioURL    string    `json:"audio_url,omitempty"`
}

// StudentExamQuestion intentionally omits correct_index, explanation_html, audio_script, and is_correct.
type StudentExamQuestion struct {
	QuestionID      uuid.UUID       `json:"question_id"`
	OrderIndex      int             `json:"order_index"`
	Section         Section         `json:"section"`
	MondaiType      MondaiType      `json:"mondai_type"`
	StimulusGroupID *uuid.UUID      `json:"stimulus_group_id,omitempty"`
	PromptText      string          `json:"prompt_text"`
	PromptHTML      string          `json:"prompt_html,omitempty"`
	NarabekaeSlots  *NarabekaeSlots `json:"narabekae_slots,omitempty"`
	AudioURL        string          `json:"audio_url,omitempty"`
	AudioPauseSec   int             `json:"audio_pause_sec"`
	ImageURL        string          `json:"image_url,omitempty"`
	Options         []StudentOption `json:"options"`
	SelectedIndex   *int16          `json:"selected_index"`
}

type ActiveSessionData struct {
	AttemptID        uuid.UUID              `json:"attempt_id"`
	SessionAttemptID uuid.UUID              `json:"session_attempt_id"`
	SessionCode      TimedSessionCode       `json:"session_code"`
	Title            string                 `json:"title"`
	OrderIndex       int                    `json:"order_index"`
	DurationMinutes  int                    `json:"duration_minutes"`
	Status           SessionAttemptStatus   `json:"status"`
	ServerNow        time.Time              `json:"server_now"`
	StartedAt        time.Time              `json:"started_at"`
	ExpiresAt        time.Time              `json:"expires_at"`
	ResumeUntil      time.Time              `json:"resume_until"`
	IsChoukai        bool                   `json:"is_choukai"`
	StimulusGroups   []StudentStimulusGroup `json:"stimulus_groups"`
	Questions        []StudentExamQuestion  `json:"questions"`
}

type AnswerInput struct {
	QuestionID    uuid.UUID `json:"question_id"`
	SelectedIndex int16     `json:"selected_index"`
}

type SaveAnswersRequest struct {
	Answers []AnswerInput `json:"answers"`
}

type SaveAnswersResponseData struct {
	SavedCount    int       `json:"saved_count"`
	AnsweredCount int       `json:"answered_count"`
	ServerNow     time.Time `json:"server_now"`
	ExpiresAt     time.Time `json:"expires_at"`
}

type ScoredSectionResult struct {
	SectionCode    ScoredSectionCode `json:"section_code"`
	Title          string            `json:"title"`
	RawEarned      float64           `json:"raw_earned"`
	RawPossible    float64           `json:"raw_possible"`
	ScaledScore    int               `json:"scaled_score"`
	MaxScore       int               `json:"max_score"`
	MinPassScore   int               `json:"min_pass_score"`
	PassedMin      bool              `json:"passed_min"`
	CorrectCount   int               `json:"correct_count"`
	TotalQuestions int               `json:"total_questions"`
}

type AttemptResultSummary struct {
	IsEstimate          bool                  `json:"is_estimate"`
	EstimatedTotalScore int                   `json:"estimated_total_score"`
	MaxTotalScore       int                   `json:"max_total_score"`
	TotalPassMark       int                   `json:"total_pass_mark"`
	EstimatedPassed     bool                  `json:"estimated_passed"`
	PassedTotal         bool                  `json:"passed_total"`
	AllSectionsPassed   bool                  `json:"all_sections_passed"`
	SectionScores       []ScoredSectionResult `json:"section_scores"`
	TotalQuestions      int                   `json:"total_questions"`
	CorrectCount        int                   `json:"correct_count"`
	IsFirstAttempt      bool                  `json:"is_first_attempt"`
	AttemptNumber       int                   `json:"attempt_number"`
	SubmittedAt         time.Time             `json:"submitted_at"`
}

type SessionSubmitResult struct {
	Attempt          AttemptState          `json:"attempt"`
	AttemptCompleted bool                  `json:"attempt_completed"`
	Result           *AttemptResultSummary `json:"result,omitempty"`
	XPAwarded        int16                 `json:"xp_awarded,omitempty"`
	TodayXP          int                   `json:"today_xp,omitempty"`
	DailyXPGoal      int                   `json:"daily_xp_goal,omitempty"`
	CurrentStreak    int                   `json:"current_streak,omitempty"`
}

type ReviewQuestion struct {
	StudentExamQuestion
	IsCorrect       bool                   `json:"is_correct"`
	CorrectIndex    int16                  `json:"correct_index"`
	ExplanationHTML string                 `json:"explanation_html"`
	AudioScript     []listening.ScriptTurn `json:"audio_script,omitempty"`
	GrammarPointID  *uuid.UUID             `json:"grammar_point_id,omitempty"`
	KanjiID         *uuid.UUID             `json:"kanji_id,omitempty"`
	KotobaID        *uuid.UUID             `json:"kotoba_id,omitempty"`
}

type ReviewSession struct {
	SessionAttemptID uuid.UUID              `json:"session_attempt_id"`
	SessionCode      TimedSessionCode       `json:"session_code"`
	Title            string                 `json:"title"`
	OrderIndex       int                    `json:"order_index"`
	Status           SessionAttemptStatus   `json:"status"`
	StimulusGroups   []StudentStimulusGroup `json:"stimulus_groups"`
	Questions        []ReviewQuestion       `json:"questions"`
}

type AttemptDetailData struct {
	Attempt        AttemptState          `json:"attempt"`
	ActiveSession  *ActiveSessionData    `json:"active_session,omitempty"`
	Result         *AttemptResultSummary `json:"result,omitempty"`
	ReviewSessions []ReviewSession       `json:"review_sessions,omitempty"`
}

// --- API Envelope ---

type Envelope[T any] struct {
	Success bool                  `json:"success"`
	Data    T                     `json:"data"`
	Meta    *utils.PaginationMeta `json:"meta,omitempty"`
}

type ErrorResponse struct {
	Success     bool        `json:"success"`
	Error       string      `json:"error"`
	Code        string      `json:"code,omitempty"`
	FieldErrors FieldErrors `json:"field_errors,omitempty"`
}

// --- Validation Helpers ---

func ValidateStimulusGroupInput(in StimulusGroupInput) (StimulusGroupInput, FieldErrors) {
	errs := FieldErrors{}
	in.Level = NormalizeLevelCode(in.Level)
	if _, ok := BlueprintForLevel(in.Level); !ok {
		errs["level"] = "Level JLPT harus N5, N4, N3, N2, atau N1."
	}
	if !in.Section.Valid() {
		errs["section"] = "Section tidak valid (moji_goi, bunpou, dokkai, choukai)."
	}
	in.Title = strings.TrimSpace(in.Title)
	if in.Title == "" || utf8.RuneCountInString(in.Title) > 200 {
		errs["title"] = "Judul stimulus wajib diisi (maks 200 karakter)."
	}
	in.ContentHTML = strings.TrimSpace(contenthtml.HTML(in.ContentHTML))
	if in.AudioScript == nil {
		in.AudioScript = []listening.ScriptTurn{}
	}
	for i := range in.AudioScript {
		in.AudioScript[i].Speaker = strings.TrimSpace(in.AudioScript[i].Speaker)
		in.AudioScript[i].Voice = strings.TrimSpace(in.AudioScript[i].Voice)
		in.AudioScript[i].Text = strings.TrimSpace(in.AudioScript[i].Text)
		if in.AudioScript[i].Voice == "" {
			in.AudioScript[i].Voice = listening.DefaultVoiceName
		}
		if !listening.IsValidVoice(in.AudioScript[i].Voice) {
			errs[fmt.Sprintf("audio_script.%d.voice", i)] = "Suara Azure TTS tidak valid."
		}
		if in.AudioScript[i].Text == "" {
			errs[fmt.Sprintf("audio_script.%d.text", i)] = "Teks naskah tidak boleh kosong."
		}
		if in.AudioScript[i].PauseMs < 0 || in.AudioScript[i].PauseMs > listening.MaxPauseMs {
			errs[fmt.Sprintf("audio_script.%d.pause_ms", i)] = "Jeda harus antara 0 dan 5000 ms."
		}
		if in.AudioScript[i].Furigana == nil {
			in.AudioScript[i].Furigana = []listening.Furigana{}
		}
	}
	if len(errs) > 0 {
		return in, errs
	}
	return in, nil
}

func ValidateQuestionInput(in QuestionInput) (QuestionInput, []StoredOption, FieldErrors) {
	errs := FieldErrors{}
	in.Level = NormalizeLevelCode(in.Level)
	isKanaPlacement := in.Level == "KANA" && in.Usage == UsagePlacement
	if !isKanaPlacement {
		if _, ok := BlueprintForLevel(in.Level); !ok {
			errs["level"] = "Level JLPT harus N5, N4, N3, N2, N1 (atau KANA untuk soal placement)."
		}
	}
	if !in.Section.Valid() {
		errs["section"] = "Section tidak valid (moji_goi, bunpou, dokkai, choukai)."
	}
	if isKanaPlacement {
		if in.Section != SectionMojiGoi || (in.MondaiType != MondaiKanjiYomi && in.MondaiType != MondaiHyouki && in.MondaiType != MondaiBunmyakuKitei) {
			errs["mondai_type"] = "Soal placement KANA harus menggunakan section moji_goi dan mondai kanji_yomi/hyouki/bunmyaku_kitei."
		}
	} else if !IsMondaiValidForLevelAndSection(in.MondaiType, in.Level, in.Section) {
		errs["mondai_type"] = "Tipe mondai tidak sesuai dengan level atau section yang dipilih."
	}
	if !in.Usage.Valid() {
		errs["usage"] = "Usage harus 'mock' atau 'placement'."
	}
	in.PromptText = strings.TrimSpace(in.PromptText)
	if in.PromptText == "" {
		errs["prompt_text"] = "Teks pertanyaan wajib diisi."
	}
	in.PromptHTML = strings.TrimSpace(contenthtml.HTML(in.PromptHTML))
	in.ExplanationHTML = strings.TrimSpace(contenthtml.HTML(in.ExplanationHTML))

	if in.PointsWeight == 0 {
		in.PointsWeight = 1.0
	}
	if in.PointsWeight <= 0 || in.PointsWeight > 100 {
		errs["points_weight"] = "Bobot poin harus lebih dari 0 dan maksimal 100."
	}

	if in.MondaiType == MondaiNarabekae {
		if in.NarabekaeSlots == nil {
			errs["narabekae_slots"] = "Soal narabekae wajib menyertakan narabekae_slots."
		} else if in.NarabekaeSlots.StarSlot < 0 || in.NarabekaeSlots.StarSlot > 3 {
			errs["narabekae_slots.star_slot"] = "Posisi bintang (star_slot) harus antara 0 dan 3."
		}
	}

	expectedOpts := ExpectedOptionCount(in.MondaiType)
	if len(in.Options) != expectedOpts {
		errs["options"] = fmt.Sprintf("Tipe mondai ini memerlukan tepat %d pilihan jawaban.", expectedOpts)
	}
	if int(in.CorrectIndex) < 0 || int(in.CorrectIndex) >= expectedOpts {
		errs["correct_index"] = fmt.Sprintf("correct_index harus antara 0 dan %d.", expectedOpts-1)
	}

	storedOpts := make([]StoredOption, len(in.Options))
	for i, opt := range in.Options {
		label := strings.TrimSpace(opt.Label)
		scriptText := strings.TrimSpace(opt.ScriptText)
		voice := strings.TrimSpace(opt.Voice)
		if label == "" && opt.ImageMediaID == nil && scriptText == "" && opt.AudioMediaID == nil {
			errs[fmt.Sprintf("options.%d", i)] = "Opsi harus memiliki label, gambar, atau audio/naskah."
		}
		if scriptText != "" {
			if voice == "" {
				voice = listening.DefaultVoiceName
			}
			if !listening.IsValidVoice(voice) {
				errs[fmt.Sprintf("options.%d.voice", i)] = "Suara Azure TTS opsi tidak valid."
			}
		}
		storedOpts[i] = StoredOption{
			Index:        i,
			Label:        label,
			ImageMediaID: opt.ImageMediaID,
			ScriptText:   scriptText,
			Voice:        voice,
			AudioMediaID: opt.AudioMediaID,
		}
	}

	if in.AudioScript == nil {
		in.AudioScript = []listening.ScriptTurn{}
	}
	for i := range in.AudioScript {
		in.AudioScript[i].Speaker = strings.TrimSpace(in.AudioScript[i].Speaker)
		in.AudioScript[i].Voice = strings.TrimSpace(in.AudioScript[i].Voice)
		in.AudioScript[i].Text = strings.TrimSpace(in.AudioScript[i].Text)
		if in.AudioScript[i].Voice == "" {
			in.AudioScript[i].Voice = listening.DefaultVoiceName
		}
		if !listening.IsValidVoice(in.AudioScript[i].Voice) {
			errs[fmt.Sprintf("audio_script.%d.voice", i)] = "Suara Azure TTS tidak valid."
		}
		if in.AudioScript[i].Text == "" {
			errs[fmt.Sprintf("audio_script.%d.text", i)] = "Teks naskah tidak boleh kosong."
		}
		if in.AudioScript[i].PauseMs < 0 || in.AudioScript[i].PauseMs > listening.MaxPauseMs {
			errs[fmt.Sprintf("audio_script.%d.pause_ms", i)] = "Jeda harus antara 0 dan 5000 ms."
		}
		if in.AudioScript[i].Furigana == nil {
			in.AudioScript[i].Furigana = []listening.Furigana{}
		}
	}

	if in.AudioPauseSec != nil && (*in.AudioPauseSec < 0 || *in.AudioPauseSec > MaxAudioPause) {
		errs["audio_pause_sec"] = fmt.Sprintf("Jeda jawab audio harus antara 0 dan %d detik.", MaxAudioPause)
	}

	if len(errs) > 0 {
		return in, nil, errs
	}
	return in, storedOpts, nil
}
