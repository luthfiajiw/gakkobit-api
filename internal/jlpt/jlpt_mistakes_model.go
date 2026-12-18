package jlpt

import (
	"hash/fnv"
	"sort"
	"strings"
	"time"

	"nihon-no-hikari-api/internal/listening"
	"nihon-no-hikari-api/pkg/utils"

	"github.com/google/uuid"
)

const (
	MinWeaknessAnswersThreshold = 5
	DefaultMistakeReviewLimit   = 10
	MaxMistakeReviewLimit       = 30
	XPMistakeReview             = int16(2)
)

type MistakeSourceType string

const (
	SourceJLPTQuestion    MistakeSourceType = "jlpt_question"
	SourceLessonQuestion  MistakeSourceType = "lesson_question"
	SourceListeningItem   MistakeSourceType = "listening_item"
	SourceReadingQuestion MistakeSourceType = "reading_question"
	SourceGrammarStar     MistakeSourceType = "grammar_star"
)

func (s MistakeSourceType) Valid() bool {
	switch s {
	case SourceJLPTQuestion, SourceLessonQuestion, SourceListeningItem, SourceReadingQuestion, SourceGrammarStar:
		return true
	default:
		return false
	}
}

type MistakeSourceContext string

const (
	ContextMock       MistakeSourceContext = "mock"
	ContextPlacement  MistakeSourceContext = "placement"
	ContextLesson     MistakeSourceContext = "lesson"
	ContextChoukai    MistakeSourceContext = "choukai"
	ContextDokkai     MistakeSourceContext = "dokkai"
	ContextBunpouStar MistakeSourceContext = "bunpou_star"
)

type MistakeStatus string

const (
	MistakeStatusActive   MistakeStatus = "active"
	MistakeStatusMastered MistakeStatus = "mastered"
	MistakeStatusArchived MistakeStatus = "archived"
)

func (s MistakeStatus) Valid() bool {
	return s == MistakeStatusActive || s == MistakeStatusMastered || s == MistakeStatusArchived
}

// MapListeningTypeToMondai maps Choukai's 6 listening item types to official JLPT listening mondai types.
func MapListeningTypeToMondai(t listening.ItemType) (MondaiType, bool) {
	switch t {
	case listening.ItemTypeKadai:
		return MondaiKadaiRikai, true
	case listening.ItemTypePoint:
		return MondaiPointRikai, true
	case listening.ItemTypeGaiyou:
		return MondaiGaiyouRikai, true
	case listening.ItemTypeHatsuwa:
		return MondaiHatsuwaHyougen, true
	case listening.ItemTypeSokuji:
		return MondaiSokujiOutou, true
	case listening.ItemTypeTougou:
		return MondaiTougouRikaiChoukai, true
	default:
		return "", false
	}
}

// --- Stored Models ---

type StoredMistakeItem struct {
	ID                     uuid.UUID
	UserID                 uuid.UUID
	SourceType             MistakeSourceType
	ItemKey                string
	SourceContext          MistakeSourceContext
	LevelCode              string
	Section                string
	MondaiType             string
	Status                 MistakeStatus
	WrongCount             int
	ConsecutiveCorrectDays int16
	LastWrongAt            time.Time
	LastCorrectLocalDay    *string // YYYY-MM-DD
	MasteredAt             *time.Time
	ArchivedAt             *time.Time
	CreatedAt              time.Time
	UpdatedAt              time.Time
}

type MondaiAnswerLogInput struct {
	UserID         uuid.UUID
	SourceType     MistakeSourceType
	SourceContext  MistakeSourceContext
	ItemKey        string
	LevelCode      string
	Section        Section
	MondaiType     MondaiType
	IsCorrect      bool
	GrammarPointID *uuid.UUID
	KanjiID        *uuid.UUID
	KotobaID       *uuid.UUID
	AnsweredAt     time.Time
}

// --- Pure Graduation State Machine ---

type MistakeReviewEvaluation struct {
	NewStatus                 MistakeStatus
	NewConsecutiveCorrectDays int16
	NewLastCorrectLocalDay    *string
	NewMasteredAt             *time.Time
	NewWrongCount             int
	NewLastWrongAt            time.Time
	Graduated                 bool
	SameDayRepeat             bool
}

// EvaluateMistakeReview applies the graduation rules:
//   - Correct on a different logical day (todayStr != last_correct_local_day): increments consecutive_correct_days;
//     graduates to 'mastered' when reaching 2.
//   - Correct on the same logical day: keeps consecutive_correct_days unchanged (at least 1 if it was 0);
//     cannot jump 1 -> 2 on the same logical day.
//   - Wrong: resets consecutive_correct_days to 0, increments wrong_count, keeps/reactivates status = 'active'.
func EvaluateMistakeReview(cur StoredMistakeItem, isCorrect bool, todayStr string, now time.Time) MistakeReviewEvaluation {
	out := MistakeReviewEvaluation{
		NewStatus:                 cur.Status,
		NewConsecutiveCorrectDays: cur.ConsecutiveCorrectDays,
		NewLastCorrectLocalDay:    cur.LastCorrectLocalDay,
		NewMasteredAt:             cur.MasteredAt,
		NewWrongCount:             cur.WrongCount,
		NewLastWrongAt:            cur.LastWrongAt,
	}

	if !isCorrect {
		out.NewStatus = MistakeStatusActive
		out.NewConsecutiveCorrectDays = 0
		out.NewMasteredAt = nil
		out.NewWrongCount = cur.WrongCount + 1
		out.NewLastWrongAt = now
		return out
	}

	sameDay := cur.LastCorrectLocalDay != nil && *cur.LastCorrectLocalDay == todayStr
	dayCopy := todayStr
	out.NewLastCorrectLocalDay = &dayCopy

	if sameDay {
		out.SameDayRepeat = true
		if out.NewConsecutiveCorrectDays < 1 {
			out.NewConsecutiveCorrectDays = 1
		}
		return out
	}

	out.NewConsecutiveCorrectDays = cur.ConsecutiveCorrectDays + 1
	if out.NewConsecutiveCorrectDays >= 2 {
		out.NewConsecutiveCorrectDays = 2
		out.NewStatus = MistakeStatusMastered
		t := now
		out.NewMasteredAt = &t
		out.Graduated = true
	} else {
		out.NewStatus = MistakeStatusActive
	}
	return out
}

// DeterministicShuffleTokens orders the 4 tokens into a deterministic non-answer pool order
// keyed by exampleID so the review quiz never leaks the answer order in JSON.
func DeterministicShuffleTokens(exampleID uuid.UUID, expected []string) []string {
	type indexed struct {
		tok string
		h   uint64
	}
	items := make([]indexed, len(expected))
	for i, tok := range expected {
		h := fnv.New64a()
		_, _ = h.Write([]byte(exampleID.String() + ":" + tok))
		items[i] = indexed{tok: tok, h: h.Sum64()}
	}
	sort.SliceStable(items, func(i, j int) bool {
		return items[i].h < items[j].h
	})
	out := make([]string, len(items))
	for i, it := range items {
		out[i] = it.tok
	}
	// If shuffle accidentally matched expected order, rotate by 1
	if len(out) > 1 {
		same := true
		for i := range out {
			if out[i] != expected[i] {
				same = false
				break
			}
		}
		if same {
			out = append(out[1:], out[0])
		}
	}
	return out
}

// --- API DTOs ---

type MistakeFilter struct {
	Status     string
	SourceType string
	Level      string
	Section    string
	MondaiType string
	Pagination utils.PaginationParams
}

type MistakeCounts struct {
	Active   int `json:"active"`
	Mastered int `json:"mastered"`
	Archived int `json:"archived"`
}

type MistakeListItem struct {
	ID                     uuid.UUID            `json:"id"`
	SourceType             MistakeSourceType    `json:"source_type"`
	SourceContext          MistakeSourceContext `json:"source_context"`
	ItemKey                string               `json:"item_key"`
	Level                  string               `json:"level"`
	Section                string               `json:"section"`
	MondaiType             string               `json:"mondai_type"`
	Status                 MistakeStatus        `json:"status"`
	WrongCount             int                  `json:"wrong_count"`
	ConsecutiveCorrectDays int16                `json:"consecutive_correct_days"`
	LastWrongAt            time.Time            `json:"last_wrong_at"`
	LastCorrectLocalDay    *string              `json:"last_correct_local_day"`
	MasteredAt             *time.Time           `json:"mastered_at"`
	ArchivedAt             *time.Time           `json:"archived_at"`
	PromptPreview          string               `json:"prompt_preview"`
	SourceTitle            string               `json:"source_title"`
}

type MistakeListData struct {
	Counts MistakeCounts     `json:"counts"`
	Items  []MistakeListItem `json:"items"`
}

type MistakeReviewOption struct {
	Index    int        `json:"index"`
	Label    string     `json:"label,omitempty"`
	ImageURL string     `json:"image_url,omitempty"`
	AudioURL string     `json:"audio_url,omitempty"`
	OptionID *uuid.UUID `json:"option_id,omitempty"`
}

type MistakeGrammarStarPayload struct {
	GrammarPointID uuid.UUID `json:"grammar_point_id"`
	ExampleID      uuid.UUID `json:"example_id"`
	Pattern        string    `json:"pattern"`
	MeaningShort   string    `json:"meaning_short"`
	Indonesian     string    `json:"indonesian"`
	Prefix         string    `json:"prefix"`
	Suffix         string    `json:"suffix"`
	StarPosition   int       `json:"star_position"`
	PoolTokens     []string  `json:"pool_tokens"`
}

// MistakeReviewItem intentionally omits correct_index, expected_tokens, explanation_html, and audio_script.
type MistakeReviewItem struct {
	MistakeID              uuid.UUID                  `json:"mistake_id"`
	SourceType             MistakeSourceType          `json:"source_type"`
	SourceContext          MistakeSourceContext       `json:"source_context"`
	Level                  string                     `json:"level"`
	Section                string                     `json:"section"`
	MondaiType             string                     `json:"mondai_type"`
	WrongCount             int                        `json:"wrong_count"`
	ConsecutiveCorrectDays int16                      `json:"consecutive_correct_days"`
	LastCorrectLocalDay    *string                    `json:"last_correct_local_day"`
	PromptText             string                     `json:"prompt_text"`
	PromptHTML             string                     `json:"prompt_html,omitempty"`
	StimulusTitle          string                     `json:"stimulus_title,omitempty"`
	StimulusHTML           string                     `json:"stimulus_html,omitempty"`
	StimulusImageURL       string                     `json:"stimulus_image_url,omitempty"`
	AudioURL               string                     `json:"audio_url,omitempty"`
	ImageURL               string                     `json:"image_url,omitempty"`
	NarabekaeSlots         *NarabekaeSlots            `json:"narabekae_slots,omitempty"`
	Options                []MistakeReviewOption      `json:"options"`
	GrammarStar            *MistakeGrammarStarPayload `json:"grammar_star"`
}

type MistakeReviewSessionData struct {
	TotalActive int                 `json:"total_active"`
	Items       []MistakeReviewItem `json:"items"`
	SessionID   *uuid.UUID          `json:"session_id,omitempty"`
}

type SubmitMistakeReviewRequest struct {
	SelectedIndex *int16     `json:"selected_index,omitempty"`
	PlacedTokens  []string   `json:"placed_tokens,omitempty"`
	SessionID     *uuid.UUID `json:"session_id,omitempty"`
}

type SubmitMistakeReviewData struct {
	MistakeID              uuid.UUID              `json:"mistake_id"`
	SourceType             MistakeSourceType      `json:"source_type"`
	IsCorrect              bool                   `json:"is_correct"`
	CorrectIndex           *int16                 `json:"correct_index,omitempty"`
	ExpectedTokens         []string               `json:"expected_tokens"`
	ExplanationHTML        string                 `json:"explanation_html"`
	AudioScript            []listening.ScriptTurn `json:"audio_script"`
	Status                 MistakeStatus          `json:"status"`
	ConsecutiveCorrectDays int16                  `json:"consecutive_correct_days"`
	Graduated              bool                   `json:"graduated"`
	SameDayRepeat          bool                   `json:"same_day_repeat"`
	XPAwarded              int16                  `json:"xp_awarded"`
	TodayXP                int                    `json:"today_xp"`
	DailyXPGoal            int                    `json:"daily_xp_goal"`
	CurrentStreak          int                    `json:"current_streak"`
}

// --- Weakness Analysis DTOs ---

type MondaiAccuracyStat struct {
	MondaiType     MondaiType `json:"mondai_type"`
	Label          string     `json:"label"`
	JapaneseName   string     `json:"japanese_name"`
	Section        Section    `json:"section"`
	TotalAnswers   int        `json:"total_answers"`
	CorrectAnswers int        `json:"correct_answers"`
	AccuracyPct    float64    `json:"accuracy_pct"`
	SufficientData bool       `json:"sufficient_data"`
}

type SectionAnalysisGroup struct {
	Section Section              `json:"section"`
	Mondai  []MondaiAccuracyStat `json:"mondai"`
}

type WeaknessRecommendation struct {
	MaterialType   string    `json:"material_type"` // grammar_point | kanji | kotoba
	MaterialID     uuid.UUID `json:"material_id"`
	Title          string    `json:"title"`
	Subtitle       string    `json:"subtitle"`
	Level          string    `json:"level"`
	WrongCount     int       `json:"wrong_count"`
	SRSSourceType  string    `json:"srs_source_type"` // grammar_topic | kanji_set | kotoba_topic
	SRSSourceID    uuid.UUID `json:"srs_source_id"`
	SRSSourceTitle string    `json:"srs_source_title"`
	SRSEnrolled    bool      `json:"srs_enrolled"`
}

type WeaknessAnalysisData struct {
	Level               string                   `json:"level"`
	MinAnswersThreshold int                      `json:"min_answers_threshold"`
	TotalLoggedAnswers  int                      `json:"total_logged_answers"`
	OverallAccuracyPct  float64                  `json:"overall_accuracy_pct"`
	Sections            []SectionAnalysisGroup   `json:"sections"`
	WeakestMondai       []MondaiAccuracyStat     `json:"weakest_mondai"`
	Recommendations     []WeaknessRecommendation `json:"recommendations"`
}

// ResolvedSourcePayload holds the full hydrated item from any of the 5 polymorphic sources,
// including server-only grading fields (never exposed directly to student review fetch).
type ResolvedSourcePayload struct {
	PromptText       string
	PromptHTML       string
	SourceTitle      string
	StimulusTitle    string
	StimulusHTML     string
	StimulusImageURL string
	AudioURL         string
	ImageURL         string
	NarabekaeSlots   *NarabekaeSlots
	Options          []MistakeReviewOption
	GrammarStar      *MistakeGrammarStarPayload
	// Server-only grading fields:
	CorrectIndex    int16
	ExpectedTokens  []string
	ExplanationHTML string
	AudioScript     []listening.ScriptTurn
}

func ParseGrammarStarKey(itemKey string) (uuid.UUID, uuid.UUID, bool) {
	parts := strings.Split(itemKey, ":")
	if len(parts) != 2 {
		return uuid.Nil, uuid.Nil, false
	}
	gpID, err1 := uuid.Parse(parts[0])
	exID, err2 := uuid.Parse(parts[1])
	if err1 != nil || err2 != nil || gpID == uuid.Nil || exID == uuid.Nil {
		return uuid.Nil, uuid.Nil, false
	}
	return gpID, exID, true
}
