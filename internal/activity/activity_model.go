package activity

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
)

const (
	DefaultTimezone     = "Asia/Jakarta"
	RolloverHour        = 4
	MaxFreezes          = 2
	FreezeMilestoneStep = 7
	DefaultHeatmapDays  = 365
	MinHeatmapDays      = 1
	MaxHeatmapDays      = 365

	KindSRSReview      = "srs_review"
	KindSRSNew         = "srs_new"
	KindLessonComplete = "lesson_complete"
	KindQuizAttempt    = "quiz_attempt"
	KindBackfill       = "backfill"

	XPSRSReview      int16 = 1
	XPSRSNew         int16 = 2
	XPLessonComplete int16 = 10
	XPQuizAttempt    int16 = 10
	XPBackfill       int16 = 0
)

var (
	ErrInvalidKind           = errors.New("jenis aktivitas tidak valid")
	ErrInvalidXP             = errors.New("nilai XP tidak boleh negatif")
	ErrInvalidIdempotencyKey = errors.New("idempotency key wajib diisi")
	ErrInvalidRefID          = errors.New("ref_id wajib diisi untuk aktivitas sekali seumur hidup")
	ErrInvalidHeatmapDays    = errors.New("parameter days harus berupa bilangan bulat antara 1 sampai 365")
)

type RecordInput struct {
	UserID          uuid.UUID
	Kind            string
	RefID           *uuid.UUID
	XP              int16
	IdempotencyKey  string
	DedupByLocalDay bool
	OncePerRef      bool
	OccurredAt      time.Time
}

type RecordResult struct {
	Recorded      bool  `json:"recorded"`
	XPAwarded     int16 `json:"xp_awarded"`
	TodayXP       int   `json:"today_xp"`
	DailyXPGoal   int   `json:"daily_xp_goal"`
	CurrentStreak int   `json:"current_streak"`
}

type AwardSummary struct {
	XPAwarded     int16 `json:"xp_awarded" example:"10"`
	TodayXP       int   `json:"today_xp" example:"30"`
	DailyXPGoal   int   `json:"daily_xp_goal" example:"50"`
	CurrentStreak int   `json:"current_streak" example:"3"`
}

func (r RecordResult) AwardSummary() AwardSummary {
	return AwardSummary{
		XPAwarded:     r.XPAwarded,
		TodayXP:       r.TodayXP,
		DailyXPGoal:   r.DailyXPGoal,
		CurrentStreak: r.CurrentStreak,
	}
}

type Recorder interface {
	Record(ctx context.Context, input RecordInput) (RecordResult, error)
}

type TodaySummary struct {
	LocalDay         string `json:"local_day" example:"2026-11-30"`
	XPToday          int    `json:"xp_today" example:"25"`
	DailyXPGoal      int    `json:"daily_xp_goal" example:"20"`
	GoalMet          bool   `json:"goal_met" example:"true"`
	CurrentStreak    int    `json:"current_streak" example:"7"`
	LongestStreak    int    `json:"longest_streak" example:"14"`
	FreezesAvailable int    `json:"freezes_available" example:"1"`
	MaxFreezes       int    `json:"max_freezes" example:"2"`
	ActiveToday      bool   `json:"active_today" example:"true"`
	StreakAtRisk     bool   `json:"streak_at_risk" example:"false"`
	NextFreezeInDays int    `json:"next_freeze_in_days" example:"7"`
}

type TodayResponse struct {
	Success bool         `json:"success" example:"true"`
	Data    TodaySummary `json:"data"`
}

type HeatmapEntry struct {
	Date        string `json:"date" example:"2026-11-28"`
	XP          int    `json:"xp" example:"30"`
	EventCount  int    `json:"event_count" example:"4"`
	Frozen      bool   `json:"frozen" example:"false"`
	HasBackfill bool   `json:"has_backfill" example:"false"`
}

type HeatmapData struct {
	StartDate string         `json:"start_date" example:"2025-12-01"`
	EndDate   string         `json:"end_date" example:"2026-11-30"`
	Days      int            `json:"days" example:"365"`
	Entries   []HeatmapEntry `json:"entries"`
}

type HeatmapResponse struct {
	Success bool        `json:"success" example:"true"`
	Data    HeatmapData `json:"data"`
}

type UserSettings struct {
	Timezone    string
	DailyXPGoal int
}

type StreakState struct {
	CurrentStreak       int
	LongestStreak       int
	LastActiveDay       *time.Time
	StreakAnchoredDay   *time.Time
	FreezesAvailable    int16
	LastFreezeMilestone int
}

func isValidKind(kind string) bool {
	switch kind {
	case KindSRSReview, KindSRSNew, KindLessonComplete, KindQuizAttempt, KindBackfill:
		return true
	default:
		return false
	}
}

// LocalDay computes the user's logical learning day with a 04:00 local rollover.
// It returns:
//   - localDateUTC: the logical calendar date at 00:00:00 UTC (safe for Postgres DATE columns)
//   - dayStartUTC:  the UTC timestamp corresponding to 04:00 local time on localDateUTC
//   - dayEndUTC:    the UTC timestamp corresponding to 04:00 local time on localDateUTC + 1 day
func LocalDay(now time.Time, tz string) (localDateUTC time.Time, dayStartUTC time.Time, dayEndUTC time.Time) {
	loc := loadLocationOrDefault(tz)
	localNow := now.In(loc)
	y, m, d := localNow.Date()
	if localNow.Hour() < RolloverHour {
		localDateUTC = time.Date(y, m, d-1, 0, 0, 0, 0, time.UTC)
	} else {
		localDateUTC = time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
	}
	dayStartLocal := time.Date(localDateUTC.Year(), localDateUTC.Month(), localDateUTC.Day(), RolloverHour, 0, 0, 0, loc)
	dayEndLocal := time.Date(localDateUTC.Year(), localDateUTC.Month(), localDateUTC.Day()+1, RolloverHour, 0, 0, 0, loc)
	return localDateUTC, dayStartLocal.UTC(), dayEndLocal.UTC()
}

func loadLocationOrDefault(tz string) *time.Location {
	if tz != "" && tz != "Local" {
		if loc, err := time.LoadLocation(tz); err == nil {
			return loc
		}
	}
	if loc, err := time.LoadLocation(DefaultTimezone); err == nil {
		return loc
	}
	return time.FixedZone("WIB", 7*3600)
}

func dateOnly(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
}
