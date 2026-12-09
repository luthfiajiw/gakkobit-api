package srs

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"nihon-no-hikari-api/pkg/db"
	"nihon-no-hikari-api/pkg/kanastroke"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

type ItemType string

const (
	ItemTypeVocabulary ItemType = "vocabulary"
	ItemTypeKanji      ItemType = "kanji"
	ItemTypeGrammar    ItemType = "grammar"
)

func (t ItemType) Valid() bool {
	switch t {
	case ItemTypeVocabulary, ItemTypeKanji, ItemTypeGrammar:
		return true
	default:
		return false
	}
}

type SourceType string

const (
	SourceTypeKotobaTopic  SourceType = "kotoba_topic"
	SourceTypeKanjiSet     SourceType = "kanji_set"
	SourceTypeGrammarTopic SourceType = "grammar_topic"
)

func (t SourceType) Valid() bool {
	switch t {
	case SourceTypeKotobaTopic, SourceTypeKanjiSet, SourceTypeGrammarTopic:
		return true
	default:
		return false
	}
}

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
	ErrTopicNotFound          = errors.New("topik tidak ditemukan atau tidak tersedia")
	ErrSourceNotFound         = errors.New("sumber SRS tidak ditemukan atau tidak tersedia")
	ErrCardNotFound           = errors.New("kartu SRS tidak ditemukan")
	ErrCardSuspended          = errors.New("kartu SRS sedang ditangguhkan karena konten tidak aktif")
	ErrLevelAccessRequired    = errors.New("akses level diperlukan untuk mempelajari konten ini")
	ErrInvalidRating          = errors.New("rating harus antara 1 sampai 4")
	ErrInvalidReviewInput     = errors.New("data review tidak valid")
	ErrInvalidEnrollmentInput = errors.New("data pendaftaran SRS tidak valid")
	ErrSourceTypeNotSupported = errors.New("tipe sumber SRS ini belum tersedia")
)

type KanjiSetInfo struct {
	SetID     uuid.UUID
	LevelID   uuid.UUID
	LevelCode string
	SetNumber int
	KanjiIDs  []uuid.UUID
}

type KanjiSetResolver interface {
	ResolveKanjiSet(ctx context.Context, setID uuid.UUID) (KanjiSetInfo, error)
}

type KanjiSetResolverFunc func(ctx context.Context, setID uuid.UUID) (KanjiSetInfo, error)

func (f KanjiSetResolverFunc) ResolveKanjiSet(ctx context.Context, setID uuid.UUID) (KanjiSetInfo, error) {
	return f(ctx, setID)
}

type GrammarTopicInfo struct {
	TopicID   uuid.UUID
	LevelID   uuid.UUID
	LevelCode string
	PointIDs  []uuid.UUID
}

type GrammarTopicResolver interface {
	ResolveGrammarTopic(ctx context.Context, topicID uuid.UUID) (GrammarTopicInfo, error)
}

type GrammarTopicResolverFunc func(ctx context.Context, topicID uuid.UUID) (GrammarTopicInfo, error)

func (f GrammarTopicResolverFunc) ResolveGrammarTopic(ctx context.Context, topicID uuid.UUID) (GrammarTopicInfo, error) {
	return f(ctx, topicID)
}

const GrammarClozeBlank = "（　　　）"

// BuildClozeSentence blanks the grammar pattern from an example sentence using
// rune-based highlight offsets first, then highlightText substring, falling back to the full sentence.
func BuildClozeSentence(japanese, highlightText string, highlightStart, highlightEnd *int) string {
	if japanese == "" {
		return ""
	}
	if highlightStart != nil && highlightEnd != nil {
		runes := []rune(japanese)
		start, end := *highlightStart, *highlightEnd
		if start >= 0 && end > start && end <= len(runes) {
			return string(runes[:start]) + GrammarClozeBlank + string(runes[end:])
		}
	}
	if highlightText != "" && strings.Contains(japanese, highlightText) {
		return strings.Replace(japanese, highlightText, GrammarClozeBlank, 1)
	}
	return japanese
}

// LevelAccessChecker controls whether a user can enroll in SRS topics belonging to a JLPT level.
type LevelAccessChecker interface {
	CanAccessLevel(ctx context.Context, userID, levelID uuid.UUID) (bool, error)
}

// AllowAllLevelAccess grants access to every active, visible level until entitlement tables exist.
type AllowAllLevelAccess struct{}

func (AllowAllLevelAccess) CanAccessLevel(context.Context, uuid.UUID, uuid.UUID) (bool, error) {
	return true, nil
}

// ActiveLevelAccess checks whether the target JLPT level exists and is active.
type ActiveLevelAccess struct {
	q db.Querier
}

func NewActiveLevelAccess(q db.Querier) ActiveLevelAccess {
	return ActiveLevelAccess{q: q}
}

func (a ActiveLevelAccess) CanAccessLevel(ctx context.Context, _ uuid.UUID, levelID uuid.UUID) (bool, error) {
	if a.q == nil {
		return false, errors.New("level access querier is nil")
	}
	if levelID == uuid.Nil {
		return false, nil
	}
	var active bool
	err := a.q.QueryRow(ctx, `SELECT is_active FROM public.levels WHERE id = $1`, levelID).Scan(&active)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return false, nil
		}
		return false, err
	}
	return active, nil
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

type EnrollRequest struct {
	SourceType SourceType `json:"source_type" example:"kotoba_topic"`
	SourceID   uuid.UUID  `json:"source_id"`
}

func (r *EnrollRequest) Validate() error {
	r.SourceType = SourceType(strings.TrimSpace(string(r.SourceType)))
	if !r.SourceType.Valid() {
		return errors.New("source_type harus salah satu dari kotoba_topic, kanji_set, atau grammar_topic")
	}
	if r.SourceID == uuid.Nil {
		return errors.New("source_id wajib diisi")
	}
	return nil
}

type EnrollmentStatus struct {
	SourceType    SourceType `json:"source_type" example:"kotoba_topic"`
	SourceID      uuid.UUID  `json:"source_id"`
	Enrolled      bool       `json:"enrolled"`
	EnrolledAt    *time.Time `json:"enrolled_at"`
	TotalCards    int        `json:"total_cards"`
	NewCards      int        `json:"new_cards"`
	LearningCards int        `json:"learning_cards"`
	ReviewCards   int        `json:"review_cards"`
	MasteredCards int        `json:"mastered_cards"`
	DueCards      int        `json:"due_cards"`
}

type EnrollmentResponse struct {
	Success bool             `json:"success" example:"true"`
	Data    EnrollmentStatus `json:"data"`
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

type KanjiRadicalInfo struct {
	ID          int16  `json:"id"`
	Character   string `json:"character"`
	NameID      string `json:"name_id"`
	StrokeCount int16  `json:"stroke_count"`
}

type KanjiCardExample struct {
	Word      string     `json:"word"`
	Reading   string     `json:"reading"`
	Furigana  []Furigana `json:"furigana"`
	MeaningID string     `json:"meaning_id"`
}

type KanjiSessionCard struct {
	Character   string             `json:"character"`
	MeaningsID  []string           `json:"meanings_id"`
	Onyomi      []string           `json:"onyomi"`
	Kunyomi     []string           `json:"kunyomi"`
	StrokeCount int16              `json:"stroke_count"`
	Radical     *KanjiRadicalInfo  `json:"radical,omitempty"`
	StrokeData  *kanastroke.Data   `json:"stroke_data,omitempty"`
	Level       string             `json:"level"`
	Examples    []KanjiCardExample `json:"examples"`
}

type GrammarSessionCard struct {
	Pattern           string     `json:"pattern"`
	MeaningShort      string     `json:"meaning_short"`
	Formula           []string   `json:"formula"`
	Level             string     `json:"level"`
	TopicTitle        string     `json:"topic_title"`
	ClozeSentence     string     `json:"cloze_sentence"`
	ExampleJapanese   string     `json:"example_japanese"`
	ExampleFurigana   []Furigana `json:"example_furigana"`
	ExampleIndonesian string     `json:"example_indonesian"`
}

type SessionCard struct {
	ItemType         ItemType            `json:"item_type" example:"vocabulary"`
	ItemID           uuid.UUID           `json:"item_id"`
	SourceType       SourceType          `json:"source_type" example:"kotoba_topic"`
	SourceID         uuid.UUID           `json:"source_id"`
	VocabularyID     uuid.UUID           `json:"vocabulary_id"`
	TopicID          uuid.UUID           `json:"topic_id"`
	TopicTitle       string              `json:"topic_title"`
	Level            string              `json:"level"`
	IsNew            bool                `json:"is_new"`
	State            int16               `json:"state"`
	Kanji            string              `json:"kanji"`
	Hiragana         string              `json:"hiragana"`
	Furigana         []Furigana          `json:"furigana"`
	Romaji           string              `json:"romaji"`
	Translation      string              `json:"translation"`
	Example          Example             `json:"example"`
	Type             string              `json:"type"`
	KanjiCard        *KanjiSessionCard   `json:"kanji_card,omitempty"`
	GrammarCard      *GrammarSessionCard `json:"grammar_card,omitempty"`
	DueAt            time.Time           `json:"due_at"`
	PreviewIntervals PreviewIntervals    `json:"preview_intervals"`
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
	ItemType       ItemType  `json:"item_type,omitempty" example:"vocabulary"`
	ItemID         uuid.UUID `json:"item_id,omitempty"`
	VocabularyID   uuid.UUID `json:"vocabulary_id,omitempty"`
	Rating         int16     `json:"rating" example:"3"`
	DurationMs     int       `json:"duration_ms" example:"2400"`
	IdempotencyKey string    `json:"idempotency_key" example:"a1b2c3d4-e5f6-7890-abcd-ef1234567890"`
}

func (r *SubmitReviewRequest) Validate() error {
	r.IdempotencyKey = strings.TrimSpace(r.IdempotencyKey)
	r.ItemType = ItemType(strings.TrimSpace(string(r.ItemType)))
	if r.ItemType == "" {
		r.ItemType = ItemTypeVocabulary
	}
	if !r.ItemType.Valid() {
		return errors.New("item_type harus salah satu dari vocabulary, kanji, atau grammar")
	}

	switch {
	case r.ItemID == uuid.Nil && r.VocabularyID != uuid.Nil:
		if r.ItemType != ItemTypeVocabulary {
			return errors.New("vocabulary_id hanya dapat digunakan untuk item_type vocabulary")
		}
		r.ItemID = r.VocabularyID
	case r.ItemID != uuid.Nil && r.VocabularyID != uuid.Nil && r.ItemID != r.VocabularyID:
		return errors.New("item_id dan vocabulary_id tidak boleh berbeda")
	}

	if r.ItemID == uuid.Nil {
		return errors.New("item_id atau vocabulary_id wajib diisi")
	}
	if r.ItemType == ItemTypeVocabulary && r.VocabularyID == uuid.Nil {
		r.VocabularyID = r.ItemID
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
	ItemType         ItemType  `json:"item_type" example:"vocabulary"`
	ItemID           uuid.UUID `json:"item_id"`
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
	ItemType     ItemType
	ItemID       uuid.UUID
	SourceType   SourceType
	SourceID     uuid.UUID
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
	KanjiCard    *KanjiSessionCard
	KanjiLevelID *uuid.UUID
	GrammarCard  *GrammarSessionCard
}

type LockedCard struct {
	UserID        uuid.UUID
	ItemType      ItemType
	ItemID        uuid.UUID
	SourceType    SourceType
	SourceID      uuid.UUID
	LevelID       uuid.UUID
	SourceActive  bool
	SourceVisible bool
	IntroducedAt  *time.Time
	CardState     CardState
}

type ReviewLog struct {
	ID              uuid.UUID
	UserID          uuid.UUID
	ItemType        ItemType
	ItemID          *uuid.UUID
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
