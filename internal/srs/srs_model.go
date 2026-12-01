package srs

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
)

const (
	RatingAgain int16 = 1
	RatingHard  int16 = 2
	RatingGood  int16 = 3
	RatingEasy  int16 = 4

	StateNew        int16 = 0
	StateLearning   int16 = 1
	StateReview     int16 = 2
	StateRelearning int16 = 3

	MasteryStabilityDays = 21.0
	DesiredRetention     = 0.9
	MaxSessionBatch      = 50
	MaxDurationMs        = 600000
	MaxIdempotencyKeyLen = 128
	RequeueWindow        = 20 * time.Minute
)

var (
	ErrTopicNotFound       = errors.New("topik tidak ditemukan atau tidak tersedia")
	ErrCardNotFound        = errors.New("kartu SRS tidak ditemukan")
	ErrCardSuspended       = errors.New("kartu SRS sedang ditangguhkan karena topik tidak aktif")
	ErrLevelAccessRequired = errors.New("akses level diperlukan untuk mempelajari topik ini")
	ErrInvalidRating       = errors.New("rating harus antara 1 sampai 4")
	ErrInvalidReviewInput  = errors.New("data review tidak valid")
)

// LevelAccessChecker controls whether a user can enroll in SRS topics belonging to a JLPT level.
type LevelAccessChecker interface {
	CanAccessLevel(ctx context.Context, userID, levelID uuid.UUID) (bool, error)
}

// AllowAllLevelAccess grants access to every active, visible level until entitlement tables exist.
type AllowAllLevelAccess struct{}

func (AllowAllLevelAccess) CanAccessLevel(context.Context, uuid.UUID, uuid.UUID) (bool, error) {
	return true, nil
}

// PublicURLResolver resolves storage bucket/path pairs into public media URLs.
type PublicURLResolver interface {
	PublicURL(bucket, path string) string
}

type CardState struct {
	State         int16
	Stability     float64
	Difficulty    float64
	ElapsedDays   int
	ScheduledDays int
	Reps          int
	Lapses        int
	DueAt         time.Time
	LastReviewAt  *time.Time
}

type IntervalPreview struct {
	Label   string `json:"label" example:"10 mnt"`
	Seconds int64  `json:"seconds" example:"600"`
}

type PreviewIntervals struct {
	Again IntervalPreview `json:"again"`
	Hard  IntervalPreview `json:"hard"`
	Good  IntervalPreview `json:"good"`
	Easy  IntervalPreview `json:"easy"`
}

type Furigana struct {
	Text    string `json:"text"`
	Reading string `json:"reading,omitempty"`
}

type Example struct {
	Japanese   string `json:"japanese"`
	Indonesian string `json:"indonesian"`
}

type TopicEnrollmentStatus struct {
	TopicID       uuid.UUID  `json:"topic_id"`
	Enrolled      bool       `json:"enrolled"`
	EnrolledAt    *time.Time `json:"enrolled_at"`
	TotalCards    int        `json:"total_cards"`
	NewCards      int        `json:"new_cards"`
	LearningCards int        `json:"learning_cards"`
	ReviewCards   int        `json:"review_cards"`
	MasteredCards int        `json:"mastered_cards"`
	DueCards      int        `json:"due_cards"`
}

type TopicStatusResponse struct {
	Success bool                  `json:"success" example:"true"`
	Data    TopicEnrollmentStatus `json:"data"`
}

type Summary struct {
	DueCount            int `json:"due_count"`
	NewAvailableCount   int `json:"new_available_count"`
	NewIntroducedToday  int `json:"new_introduced_today"`
	DailyNewLimit       int `json:"daily_new_limit"`
	EnrolledTopicsCount int `json:"enrolled_topics_count"`
	TotalCards          int `json:"total_cards"`
}

type SummaryResponse struct {
	Success bool    `json:"success" example:"true"`
	Data    Summary `json:"data"`
}

type SessionCard struct {
	VocabularyID     uuid.UUID        `json:"vocabulary_id"`
	TopicID          uuid.UUID        `json:"topic_id"`
	TopicTitle       string           `json:"topic_title"`
	Level            string           `json:"level"`
	IsNew            bool             `json:"is_new"`
	State            int16            `json:"state"`
	Kanji            string           `json:"kanji"`
	Hiragana         string           `json:"hiragana"`
	Furigana         []Furigana       `json:"furigana"`
	Romaji           string           `json:"romaji"`
	Translation      string           `json:"translation"`
	Example          Example          `json:"example"`
	Type             string           `json:"type"`
	AudioURL         *string          `json:"audio_url"`
	DueAt            time.Time        `json:"due_at"`
	PreviewIntervals PreviewIntervals `json:"preview_intervals"`
}

type SessionData struct {
	Cards        []SessionCard `json:"cards"`
	DueRemaining int           `json:"due_remaining"`
	NewRemaining int           `json:"new_remaining"`
	SessionTotal int           `json:"session_total"`
}

type SessionResponse struct {
	Success bool        `json:"success" example:"true"`
	Data    SessionData `json:"data"`
}

type SubmitReviewRequest struct {
	VocabularyID   uuid.UUID `json:"vocabulary_id"`
	Rating         int16     `json:"rating" example:"3"`
	DurationMs     int       `json:"duration_ms" example:"2400"`
	IdempotencyKey string    `json:"idempotency_key" example:"a1b2c3d4-e5f6-7890-abcd-ef1234567890"`
}

func (r *SubmitReviewRequest) Validate() error {
	r.IdempotencyKey = strings.TrimSpace(r.IdempotencyKey)
	if r.VocabularyID == uuid.Nil {
		return errors.New("vocabulary_id wajib diisi")
	}
	if r.Rating < RatingAgain || r.Rating > RatingEasy {
		return ErrInvalidRating
	}
	if r.DurationMs < 0 || r.DurationMs > MaxDurationMs {
		return errors.New("duration_ms harus antara 0 sampai 600000")
	}
	if r.IdempotencyKey == "" || utf8.RuneCountInString(r.IdempotencyKey) > MaxIdempotencyKeyLen {
		return errors.New("idempotency_key wajib diisi dan maksimal 128 karakter")
	}
	return nil
}

type SubmitReviewData struct {
	VocabularyID     uuid.UUID `json:"vocabulary_id"`
	Rating           int16     `json:"rating"`
	State            int16     `json:"state"`
	Stability        float64   `json:"stability"`
	Difficulty       float64   `json:"difficulty"`
	ScheduledDays    int       `json:"scheduled_days"`
	NextDueAt        time.Time `json:"next_due_at"`
	RequeueInSession bool      `json:"requeue_in_session"`
	XPAwarded        int16     `json:"xp_awarded"`
	TodayXP          int       `json:"today_xp"`
	DailyXPGoal      int       `json:"daily_xp_goal"`
	CurrentStreak    int       `json:"current_streak"`
}

type SubmitReviewResponse struct {
	Success bool             `json:"success" example:"true"`
	Data    SubmitReviewData `json:"data"`
}

var CanonicalJLPTLevels = []string{"N5", "N4", "N3", "N2", "N1"}

type LevelMastery struct {
	LevelCode     string `json:"level_code" example:"N5"`
	TotalVocab    int    `json:"total_vocab" example:"120"`
	EnrolledVocab int    `json:"enrolled_vocab" example:"45"`
	LearningVocab int    `json:"learning_vocab" example:"20"`
	MasteredVocab int    `json:"mastered_vocab" example:"15"`
}

type Accuracy30d struct {
	TotalReviews    int     `json:"total_reviews" example:"120"`
	CorrectReviews  int     `json:"correct_reviews" example:"105"`
	AccuracyPercent float64 `json:"accuracy_percent" example:"87.5"`
}

type StatsData struct {
	MasteryByLevel []LevelMastery `json:"mastery_by_level"`
	Accuracy30d    Accuracy30d    `json:"accuracy_30d"`
}

type StatsResponse struct {
	Success bool      `json:"success" example:"true"`
	Data    StatsData `json:"data"`
}

// Internal repository projection types

type UserSRSConfig struct {
	Timezone      string
	DailyNewLimit int
}

type TopicInfo struct {
	ID        uuid.UUID
	LevelID   uuid.UUID
	IsActive  bool
	IsVisible bool
}

type SessionCardRow struct {
	VocabularyID uuid.UUID
	TopicID      uuid.UUID
	TopicTitle   string
	Level        string
	IntroducedAt *time.Time
	CardState    CardState
	Kanji        string
	Hiragana     string
	Furigana     []Furigana
	Romaji       string
	Translation  string
	Example      Example
	Type         string
	AudioBucket  string
	AudioPath    string
}

type LockedCard struct {
	UserID       uuid.UUID
	VocabularyID uuid.UUID
	TopicID      uuid.UUID
	TopicActive  bool
	TopicVisible bool
	IntroducedAt *time.Time
	CardState    CardState
}

type ReviewLog struct {
	ID              uuid.UUID
	UserID          uuid.UUID
	VocabularyID    *uuid.UUID
	Rating          int16
	StateBefore     int16
	StateAfter      int16
	StabilityAfter  float64
	DifficultyAfter float64
	ScheduledDays   int
	DurationMs      int
	ReviewedAt      time.Time
	IdempotencyKey  string
	CurrentDueAt    *time.Time
}
