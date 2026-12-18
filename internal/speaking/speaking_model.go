package speaking

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"nihon-no-hikari-api/internal/activity"
	"nihon-no-hikari-api/internal/speech"
	"nihon-no-hikari-api/pkg/utils"

	"github.com/google/uuid"
)

const (
	DefaultDailyQuota     = 50
	DefaultMaxDurationSec = 15
	MaxItemKeyLength      = 200
	MaxReferenceTextRunes = 1000
	XPSpeaking            = activity.XPPracticeComplete
)

type SourceType string

const (
	SourceTypeKotoba    SourceType = "kotoba"
	SourceTypeGrammar   SourceType = "grammar"
	SourceTypeReading   SourceType = "reading"
	SourceTypeListening SourceType = "listening"
)

var ValidSourceTypes = []SourceType{
	SourceTypeKotoba,
	SourceTypeGrammar,
	SourceTypeReading,
	SourceTypeListening,
}

func (s SourceType) Valid() bool {
	for _, v := range ValidSourceTypes {
		if s == v {
			return true
		}
	}
	return false
}

var CanonicalJLPTLevels = []string{"N5", "N4", "N3", "N2", "N1"}

var (
	ErrQuotaExceeded       = errors.New("kuota latihan pelafalan harian telah habis")
	ErrLevelAccessRequired = errors.New("akses level diperlukan untuk mengakses materi pelafalan ini")
	ErrSpeechNotConfigured = errors.New("layanan penilaian pelafalan belum dikonfigurasi")
	ErrSpeechTimeout       = errors.New("layanan suara terlalu lama merespons; silakan coba lagi")
	ErrSpeechUpstream      = errors.New("layanan suara gagal membuat token; silakan coba lagi")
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

type MediaURLBuilder interface {
	Enabled() bool
	PublicURL(bucket, path string) string
}

type TokenExchanger interface {
	ExchangeToken(ctx context.Context) (speech.TokenData, error)
}

// Compile-time check that *speech.Handler satisfies TokenExchanger.
var _ TokenExchanger = (*speech.Handler)(nil)

type Furigana struct {
	Text    string `json:"text"`
	Reading string `json:"reading,omitempty"`
}

type QuotaInfo struct {
	DailyLimit         int    `json:"daily_limit" example:"50"`
	UsedToday          int    `json:"used_today" example:"3"`
	Remaining          int    `json:"remaining" example:"47"`
	MaxDurationSeconds int    `json:"max_duration_seconds" example:"15"`
	LocalDay           string `json:"local_day" example:"2026-12-05"`
}

type AssessmentTokenData struct {
	Token     string    `json:"token"`
	Region    string    `json:"region" example:"southeastasia"`
	ExpiresAt time.Time `json:"expires_at"`
	Quota     QuotaInfo `json:"quota"`
}

type RecordResultRequest struct {
	ResultID          *uuid.UUID `json:"result_id,omitempty"`
	SourceType        SourceType `json:"source_type" example:"kotoba"`
	ItemKey           string     `json:"item_key" example:"word:a1b2c3d4-e5f6-7890-abcd-ef1234567890"`
	Level             string     `json:"level,omitempty" example:"N5"`
	ReferenceText     string     `json:"reference_text" example:"おはようございます"`
	DurationMs        int        `json:"duration_ms" example:"3400"`
	OverallScore      float64    `json:"overall_score" example:"88.5"`
	AccuracyScore     float64    `json:"accuracy_score" example:"90"`
	FluencyScore      float64    `json:"fluency_score" example:"85"`
	CompletenessScore float64    `json:"completeness_score" example:"92"`
}

type RecordResultData struct {
	SourceType            SourceType `json:"source_type"`
	ItemKey               string     `json:"item_key"`
	OverallScore          float64    `json:"overall_score"`
	BestOverallScore      float64    `json:"best_overall_score"`
	BestAccuracyScore     float64    `json:"best_accuracy_score"`
	BestFluencyScore      float64    `json:"best_fluency_score"`
	BestCompletenessScore float64    `json:"best_completeness_score"`
	IsNewBest             bool       `json:"is_new_best"`
	AttemptsCount         int        `json:"attempts_count"`
	Quota                 QuotaInfo  `json:"quota"`
	XPAwarded             int16      `json:"xp_awarded"`
	TodayXP               int        `json:"today_xp"`
	DailyXPGoal           int        `json:"daily_xp_goal"`
	CurrentStreak         int        `json:"current_streak"`
}

type ShadowingFilter struct {
	Level      string
	Source     string
	Pagination utils.PaginationParams
}

type ShadowingItem struct {
	SourceType       SourceType `json:"source_type"`
	ItemKey          string     `json:"item_key"`
	Level            string     `json:"level"`
	Japanese         string     `json:"japanese"`
	Furigana         []Furigana `json:"furigana,omitempty"`
	Reading          string     `json:"reading,omitempty"`
	TranslationID    string     `json:"translation_id"`
	ContextTitle     string     `json:"context_title"`
	AudioURL         string     `json:"audio_url,omitempty"`
	BestOverallScore *float64   `json:"best_overall_score"`
	AttemptsCount    int        `json:"attempts_count"`
}

// Internal storage structs

type BestScoreRow struct {
	SourceType            SourceType
	ItemKey               string
	BestOverallScore      float64
	BestAccuracyScore     float64
	BestFluencyScore      float64
	BestCompletenessScore float64
	AttemptsCount         int
}

type LevelRow struct {
	ID   uuid.UUID
	Code string
}

type KotobaShadowingRow struct {
	VocabID           uuid.UUID
	LevelCode         string
	TopicTitle        string
	Kanji             string
	Hiragana          string
	FuriganaJSON      []byte
	Translation       string
	ExampleJapanese   string
	ExampleIndonesian string
}

type GrammarShadowingRow struct {
	ExampleID    uuid.UUID
	LevelCode    string
	Pattern      string
	MeaningShort string
	Japanese     string
	FuriganaJSON []byte
	Indonesian   string
}

type ReadingShadowingRow struct {
	ReadingID        uuid.UUID
	LevelCode        string
	Title            string
	AnnotationJSON   []byte
	TranslationsJSON []byte
}

type ListeningShadowingRow struct {
	ItemID          uuid.UUID
	LevelCode       string
	SetTitle        string
	ScriptJSON      []byte
	AudioBucket     string
	AudioObjectPath string
}

// Response envelopes

type QuotaResponse struct {
	Success bool      `json:"success" example:"true"`
	Data    QuotaInfo `json:"data"`
}

type AssessmentTokenResponse struct {
	Success bool                `json:"success" example:"true"`
	Data    AssessmentTokenData `json:"data"`
}

type RecordResultResponse struct {
	Success bool             `json:"success" example:"true"`
	Data    RecordResultData `json:"data"`
}

type ShadowingResponse struct {
	Success bool                  `json:"success" example:"true"`
	Data    []ShadowingItem       `json:"data"`
	Meta    *utils.PaginationMeta `json:"meta,omitempty"`
}

type ErrorResponse struct {
	Success     bool        `json:"success" example:"false"`
	Error       string      `json:"error"`
	FieldErrors FieldErrors `json:"field_errors,omitempty"`
}

func validLevel(code string) bool {
	for _, c := range CanonicalJLPTLevels {
		if code == c {
			return true
		}
	}
	return false
}

func levelRank(code string) int {
	for i, c := range CanonicalJLPTLevels {
		if code == c {
			return i
		}
	}
	return len(CanonicalJLPTLevels)
}

func sourceRank(src SourceType) int {
	for i, v := range ValidSourceTypes {
		if src == v {
			return i
		}
	}
	return len(ValidSourceTypes)
}

func isValidScore(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0) && v >= 0 && v <= 100
}

func hasInvalidKeyChars(s string) bool {
	for _, r := range s {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return true
		}
	}
	return false
}

func (r *RecordResultRequest) Validate(maxDurationSec int) error {
	if maxDurationSec <= 0 {
		maxDurationSec = DefaultMaxDurationSec
	}
	maxDurationMs := maxDurationSec * 1000

	e := FieldErrors{}
	r.SourceType = SourceType(strings.ToLower(strings.TrimSpace(string(r.SourceType))))
	r.ItemKey = strings.TrimSpace(r.ItemKey)
	r.Level = strings.ToUpper(strings.TrimSpace(r.Level))
	r.ReferenceText = strings.TrimSpace(r.ReferenceText)
	if r.ResultID != nil && *r.ResultID == uuid.Nil {
		e["result_id"] = "result_id tidak valid."
	}

	if !r.SourceType.Valid() {
		e["source_type"] = "source_type harus salah satu dari kotoba, grammar, reading, atau listening."
	}
	if r.ItemKey == "" || len(r.ItemKey) > MaxItemKeyLength || hasInvalidKeyChars(r.ItemKey) {
		e["item_key"] = fmt.Sprintf("item_key wajib diisi tanpa spasi, maksimal %d karakter.", MaxItemKeyLength)
	}
	if r.Level != "" && !validLevel(r.Level) {
		e["level"] = "Level harus salah satu dari N5, N4, N3, N2, atau N1."
	}
	if r.ReferenceText == "" || utf8.RuneCountInString(r.ReferenceText) > MaxReferenceTextRunes {
		e["reference_text"] = fmt.Sprintf("reference_text wajib diisi, maksimal %d karakter.", MaxReferenceTextRunes)
	}
	if r.DurationMs < 1 || r.DurationMs > maxDurationMs {
		e["duration_ms"] = fmt.Sprintf("duration_ms harus antara 1 sampai %d ms.", maxDurationMs)
	}
	if !isValidScore(r.OverallScore) {
		e["overall_score"] = "overall_score harus berada di antara 0 sampai 100."
	}
	if !isValidScore(r.AccuracyScore) {
		e["accuracy_score"] = "accuracy_score harus berada di antara 0 sampai 100."
	}
	if !isValidScore(r.FluencyScore) {
		e["fluency_score"] = "fluency_score harus berada di antara 0 sampai 100."
	}
	if !isValidScore(r.CompletenessScore) {
		e["completeness_score"] = "completeness_score harus berada di antara 0 sampai 100."
	}

	if len(e) > 0 {
		return e
	}
	return nil
}

func (f *ShadowingFilter) Validate() error {
	e := FieldErrors{}
	f.Level = strings.ToUpper(strings.TrimSpace(f.Level))
	if f.Level != "" && !validLevel(f.Level) {
		e["level"] = "Level harus salah satu dari N5, N4, N3, N2, atau N1."
	}
	f.Source = strings.ToLower(strings.TrimSpace(f.Source))
	if f.Source == "" {
		f.Source = "all"
	}
	if f.Source != "all" && !SourceType(f.Source).Valid() {
		e["source"] = "source harus salah satu dari all, kotoba, grammar, reading, atau listening."
	}
	if len(e) > 0 {
		return e
	}
	return nil
}

func roundScore(v float64) float64 {
	return math.Round(v*100) / 100
}
