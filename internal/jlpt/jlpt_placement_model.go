package jlpt

import (
	"errors"
	"fmt"
	"math"
	"sort"
	"time"

	"github.com/google/uuid"
)

const (
	PlacementPassThresholdPct = 70
	PlacementStageTargetCount = 10
	PlacementCooldownDuration = 7 * 24 * time.Hour
)

type PlacementStage string

const (
	StageKana PlacementStage = "kana"
	StageN5   PlacementStage = "N5"
	StageN4   PlacementStage = "N4"
	StageN3   PlacementStage = "N3"
	StageN2   PlacementStage = "N2"
	StageN1   PlacementStage = "N1"
)

var OrderedPlacementStages = []PlacementStage{
	StageKana, StageN5, StageN4, StageN3, StageN2, StageN1,
}

func (s PlacementStage) Valid() bool {
	for _, v := range OrderedPlacementStages {
		if s == v {
			return true
		}
	}
	return false
}

func (s PlacementStage) Order() int {
	for i, v := range OrderedPlacementStages {
		if s == v {
			return i
		}
	}
	return -1
}

func (s PlacementStage) Title() string {
	switch s {
	case StageKana:
		return "Tahap Kana (Hiragana & Katakana)"
	case StageN5:
		return "Tahap JLPT N5 (Dasar)"
	case StageN4:
		return "Tahap JLPT N4 (Menengah Awal)"
	case StageN3:
		return "Tahap JLPT N3 (Menengah)"
	case StageN2:
		return "Tahap JLPT N2 (Menengah Atas)"
	case StageN1:
		return "Tahap JLPT N1 (Mahir)"
	default:
		return string(s)
	}
}

type PlacementAttemptStatus string

const (
	PlacementStatusInProgress PlacementAttemptStatus = "in_progress"
	PlacementStatusCompleted  PlacementAttemptStatus = "completed"
	PlacementStatusAbandoned  PlacementAttemptStatus = "abandoned"
)

type PlacementStageStatus string

const (
	PlacementStageInProgress PlacementStageStatus = "in_progress"
	PlacementStagePassed     PlacementStageStatus = "passed"
	PlacementStageFailed     PlacementStageStatus = "failed"
)

var (
	ErrPlacementCooldown = errors.New("placement test baru dapat diulang 7 hari setelah percobaan selesai terakhir")
	ErrStageLocked       = errors.New("tahap placement ini tidak sedang aktif")
)

// --- Stored Models ---

type UserPlacementProfile struct {
	PlacementLevel        *string
	PlacementCompletedAt  *time.Time
	OnboardingDismissedAt *time.Time
}

type StoredPlacementAttempt struct {
	ID                 uuid.UUID
	UserID             uuid.UUID
	Status             PlacementAttemptStatus
	CurrentStage       PlacementStage
	HighestPassedStage *PlacementStage
	CurrentLevel       string
	RecommendedLevel   string
	SkillBreakdown     []PlacementSkillStat
	StartedAt          time.Time
	CompletedAt        *time.Time
}

type StoredPlacementStageAttempt struct {
	ID             uuid.UUID
	AttemptID      uuid.UUID
	StageCode      PlacementStage
	StageOrder     int
	QuestionIDs    []uuid.UUID
	Status         PlacementStageStatus
	TotalQuestions int
	CorrectCount   int
	AccuracyPct    float64
	StartedAt      time.Time
	SubmittedAt    *time.Time
}

type StoredPlacementAnswer struct {
	AttemptID      uuid.UUID
	StageAttemptID uuid.UUID
	QuestionID     uuid.UUID
	SelectedIndex  int16
	IsCorrect      bool
	AnsweredAt     time.Time
}

// --- API DTOs ---

type PlacementStatusData struct {
	PlacementLevel           *string          `json:"placement_level"`
	PlacementCompletedAt     *time.Time       `json:"placement_completed_at"`
	OnboardingDismissedAt    *time.Time       `json:"onboarding_dismissed_at"`
	ShouldPromptOnboarding   bool             `json:"should_prompt_onboarding"`
	CanStart                 bool             `json:"can_start"`
	CooldownRemainingSeconds int64            `json:"cooldown_remaining_seconds"`
	NextAvailableAt          *time.Time       `json:"next_available_at"`
	InProgressAttemptID      *uuid.UUID       `json:"in_progress_attempt_id"`
	LatestCompletedAttemptID *uuid.UUID       `json:"latest_completed_attempt_id"`
	AvailableStages          []PlacementStage `json:"available_stages"`
	ServerNow                time.Time        `json:"server_now"`
}

type DismissOnboardingData struct {
	DismissedAt time.Time `json:"dismissed_at"`
}

type PlacementStageHistoryItem struct {
	StageCode      PlacementStage       `json:"stage_code"`
	StageOrder     int                  `json:"stage_order"`
	Status         PlacementStageStatus `json:"status"`
	TotalQuestions int                  `json:"total_questions"`
	CorrectCount   int                  `json:"correct_count"`
	AccuracyPct    float64              `json:"accuracy_pct"`
	StartedAt      time.Time            `json:"started_at"`
	SubmittedAt    *time.Time           `json:"submitted_at"`
}

type PlacementActiveStage struct {
	StageAttemptID uuid.UUID              `json:"stage_attempt_id"`
	StageCode      PlacementStage         `json:"stage_code"`
	StageOrder     int                    `json:"stage_order"`
	Title          string                 `json:"title"`
	StimulusGroups []StudentStimulusGroup `json:"stimulus_groups"`
	Questions      []StudentExamQuestion  `json:"questions"`
}

type PlacementSkillStat struct {
	Skill          string  `json:"skill"` // kana | moji_goi | bunpou | dokkai | choukai
	Label          string  `json:"label"`
	TotalAnswers   int     `json:"total_answers"`
	CorrectAnswers int     `json:"correct_answers"`
	AccuracyPct    float64 `json:"accuracy_pct"`
}

type PlacementCourseRecommendation struct {
	CourseID  uuid.UUID `json:"course_id"`
	Slug      string    `json:"slug"`
	Title     string    `json:"title"`
	LevelCode string    `json:"level_code"`
}

type PlacementWeakModuleCTA struct {
	Skill       string  `json:"skill"`
	Label       string  `json:"label"`
	Route       string  `json:"route"`
	AccuracyPct float64 `json:"accuracy_pct"`
}

type PlacementResultData struct {
	CurrentLevel         string                         `json:"current_level"`
	RecommendedLevel     string                         `json:"recommended_level"`
	IsRecommendationOnly bool                           `json:"is_recommendation_only"`
	SummaryText          string                         `json:"summary_text"`
	RecommendedCourse    *PlacementCourseRecommendation `json:"recommended_course"`
	SkillBreakdown       []PlacementSkillStat           `json:"skill_breakdown"`
	WeakModuleCTAs       []PlacementWeakModuleCTA       `json:"weak_module_ctas"`
	CompletedAt          time.Time                      `json:"completed_at"`
}

type PlacementAttemptDetail struct {
	AttemptID        uuid.UUID                   `json:"attempt_id"`
	Status           PlacementAttemptStatus      `json:"status"`
	CurrentStage     PlacementStage              `json:"current_stage"`
	AvailableStages  []PlacementStage            `json:"available_stages"`
	PassThresholdPct int                         `json:"pass_threshold_pct"`
	StartedAt        time.Time                   `json:"started_at"`
	CompletedAt      *time.Time                  `json:"completed_at"`
	StageHistory     []PlacementStageHistoryItem `json:"stage_history"`
	ActiveStage      *PlacementActiveStage       `json:"active_stage"`
	Result           *PlacementResultData        `json:"result"`
}

type SubmitPlacementStageRequest struct {
	Answers []AnswerInput `json:"answers"`
}

type SubmitPlacementStageData struct {
	StageCode        PlacementStage         `json:"stage_code"`
	TotalQuestions   int                    `json:"total_questions"`
	CorrectCount     int                    `json:"correct_count"`
	AccuracyPct      float64                `json:"accuracy_pct"`
	Passed           bool                   `json:"passed"`
	AttemptCompleted bool                   `json:"attempt_completed"`
	NextStageCode    *PlacementStage        `json:"next_stage_code,omitempty"`
	Attempt          PlacementAttemptDetail `json:"attempt"`
}

type AbandonPlacementData struct {
	AttemptID uuid.UUID              `json:"attempt_id"`
	Status    PlacementAttemptStatus `json:"status"`
}

// --- Pure Placement Outcome Helpers ---

func StagePassed(correctCount, totalQuestions int) (bool, float64) {
	if totalQuestions <= 0 {
		return false, 0
	}
	pct := math.Round(float64(correctCount)*1000.0/float64(totalQuestions)) / 10.0
	return correctCount*100 >= totalQuestions*PlacementPassThresholdPct, pct
}

func DeterminePlacementLevels(highestPassed *PlacementStage) (currentLevel, recommendedLevel, summary string) {
	if highestPassed == nil {
		return "Pra-Kana", "N5", "Kamu belum lulus tahap Kana. Kami merekomendasikan mulai dari pengenalan Hiragana & Katakana pada level dasar (N5)."
	}
	switch *highestPassed {
	case StageKana:
		return "Kana", "N5", "Kamu sudah menguasai Kana! Kami merekomendasikan mulai belajar materi JLPT N5."
	case StageN5:
		return "N5", "N4", "Kamu lulus tahap JLPT N5! Kami merekomendasikan melanjutkan ke materi JLPT N4."
	case StageN4:
		return "N4", "N3", "Kamu lulus tahap JLPT N4! Kami merekomendasikan melanjutkan ke materi JLPT N3."
	case StageN3:
		return "N3", "N2", "Kamu lulus tahap JLPT N3! Kami merekomendasikan melanjutkan ke materi JLPT N2."
	case StageN2:
		return "N2", "N1", "Kamu lulus tahap JLPT N2! Kami merekomendasikan melanjutkan ke materi JLPT N1."
	case StageN1:
		return "N1", "N1", "Luar biasa! Kamu lulus hingga tahap JLPT N1. Terus pertajam kemampuanmu lewat simulasi Mock JLPT N1."
	default:
		return "Pra-Kana", "N5", "Kami merekomendasikan mulai dari level dasar (N5)."
	}
}

func SkillLabelAndRoute(skill string) (label, ctaLabel, route string) {
	switch skill {
	case "kana":
		return "Kana (Hiragana & Katakana)", "Pelajari Hiragana & Katakana", "/courses"
	case string(SectionMojiGoi):
		return "Kosakata & Kanji", "Perkuat Kosakata (Kotoba)", "/kotoba"
	case string(SectionBunpou):
		return "Tata Bahasa (Bunpou)", "Perkuat Tata Bahasa (Bunpou)", "/bunpou"
	case string(SectionDokkai):
		return "Membaca (Dokkai)", "Latih Membaca (Dokkai)", "/dokkai"
	case string(SectionChoukai):
		return "Mendengarkan (Choukai)", "Latih Mendengarkan (Choukai)", "/choukai"
	default:
		return skill, fmt.Sprintf("Latih %s", skill), "/courses"
	}
}

func BuildWeakModuleCTAs(breakdown []PlacementSkillStat) []PlacementWeakModuleCTA {
	ctas := make([]PlacementWeakModuleCTA, 0)
	for _, st := range breakdown {
		if st.TotalAnswers == 0 {
			continue
		}
		if st.AccuracyPct < float64(PlacementPassThresholdPct) {
			_, ctaLabel, route := SkillLabelAndRoute(st.Skill)
			ctas = append(ctas, PlacementWeakModuleCTA{
				Skill:       st.Skill,
				Label:       ctaLabel,
				Route:       route,
				AccuracyPct: st.AccuracyPct,
			})
		}
	}
	sort.Slice(ctas, func(i, j int) bool {
		return ctas[i].AccuracyPct < ctas[j].AccuracyPct
	})
	return ctas
}
