package activity

import (
	"context"
	"fmt"
	"strings"
	"time"

	"nihon-no-hikari-api/pkg/db"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

type Service interface {
	Recorder
	GetToday(ctx context.Context, userID uuid.UUID) (TodaySummary, error)
	GetHeatmap(ctx context.Context, userID uuid.UUID, days int) (HeatmapData, error)
	CompletePractice(ctx context.Context, userID uuid.UUID, req PracticeCompleteRequest) (PracticeCompleteData, error)
	GetLearningProgress(ctx context.Context, userID uuid.UUID) (LearningProgress, error)
}

type service struct {
	tx                 db.WithTx
	repo               Repository
	clock              func() time.Time
	speakingDailyLimit int
}

func NewService(tx db.WithTx, repo Repository) Service {
	return NewServiceWithSpeakingQuota(tx, repo, DefaultSpeakingDailyQuota)
}

func NewServiceWithSpeakingQuota(tx db.WithTx, repo Repository, speakingDailyLimit int) Service {
	if speakingDailyLimit <= 0 {
		speakingDailyLimit = DefaultSpeakingDailyQuota
	}
	return &service{
		tx:                 tx,
		repo:               repo,
		clock:              time.Now,
		speakingDailyLimit: speakingDailyLimit,
	}
}

func (s *service) now() time.Time {
	if s.clock != nil {
		return s.clock()
	}
	return time.Now()
}

func (s *service) execTx(ctx context.Context, fn func(repo Repository) error) error {
	if s.tx != nil {
		return s.tx.Exec(ctx, func(tx pgx.Tx) error {
			return fn(s.repo.UseTx(tx))
		})
	}
	return fn(s.repo)
}

func (s *service) Record(ctx context.Context, input RecordInput) (RecordResult, error) {
	return s.record(ctx, input, nil)
}

func (s *service) record(ctx context.Context, input RecordInput, shouldAward func(Repository, time.Time) (bool, error)) (RecordResult, error) {
	if !isValidKind(input.Kind) {
		return RecordResult{}, ErrInvalidKind
	}
	if input.XP < 0 {
		return RecordResult{}, ErrInvalidXP
	}
	if input.OncePerRef && (input.RefID == nil || *input.RefID == uuid.Nil) {
		return RecordResult{}, ErrInvalidRefID
	}
	keyBase := strings.TrimSpace(input.IdempotencyKey)
	if !input.OncePerRef && !input.DedupByLocalDay && keyBase == "" {
		return RecordResult{}, ErrInvalidIdempotencyKey
	}

	occurredAt := input.OccurredAt
	if occurredAt.IsZero() {
		occurredAt = s.now()
	}

	var result RecordResult
	err := s.execTx(ctx, func(repo Repository) error {
		settings, err := repo.GetUserSettings(ctx, input.UserID)
		if err != nil {
			return err
		}

		localDay, _, _ := LocalDay(occurredAt, settings.Timezone)

		// Lock user_streaks before checking/inserting events to match GetToday/GetHeatmap lock order
		// and serialize concurrent OncePerRef claims for the same user.
		state, err := repo.EnsureAndLockStreak(ctx, input.UserID)
		if err != nil {
			return err
		}

		idempotencyKey := keyBase
		if input.OncePerRef {
			if idempotencyKey == "" {
				idempotencyKey = fmt.Sprintf("%s:%s", input.Kind, input.RefID.String())
			}
		} else if input.DedupByLocalDay {
			localDayStr := localDay.Format("2006-01-02")
			if keyBase != "" {
				idempotencyKey = fmt.Sprintf("%s:%s", keyBase, localDayStr)
			} else {
				refPart := "none"
				if input.RefID != nil {
					refPart = input.RefID.String()
				}
				idempotencyKey = fmt.Sprintf("%s:%s:%s", input.Kind, refPart, localDayStr)
			}
		}

		alreadyExists := false
		if input.OncePerRef {
			alreadyExists, err = repo.HasEventByKindAndRef(ctx, input.UserID, input.Kind, *input.RefID)
			if err != nil {
				return err
			}
		}
		if !alreadyExists && shouldAward != nil {
			award, err := shouldAward(repo, occurredAt)
			if err != nil {
				return err
			}
			alreadyExists = !award
		}

		recorded := false
		if !alreadyExists {
			recorded, err = repo.InsertEventIfNotExists(
				ctx,
				uuid.New(),
				input.UserID,
				input.Kind,
				input.RefID,
				input.XP,
				localDay,
				idempotencyKey,
				occurredAt,
			)
			if err != nil {
				return err
			}
		}

		hasNewActivity := recorded && input.Kind != KindBackfill
		nextState, freezeDays, changed := evaluateStreakState(state, localDay, hasNewActivity)
		if len(freezeDays) > 0 {
			if err := repo.InsertFreezeDays(ctx, input.UserID, freezeDays); err != nil {
				return err
			}
		}
		if changed {
			if err := repo.UpdateStreak(ctx, input.UserID, nextState); err != nil {
				return err
			}
		}

		todayXP, err := repo.SumTodayXP(ctx, input.UserID, localDay)
		if err != nil {
			return err
		}

		var xpAwarded int16
		if recorded {
			xpAwarded = input.XP
		}

		result = RecordResult{
			Recorded:      recorded,
			XPAwarded:     xpAwarded,
			TodayXP:       todayXP,
			DailyXPGoal:   settings.DailyXPGoal,
			CurrentStreak: nextState.CurrentStreak,
		}
		return nil
	})
	if err != nil {
		return RecordResult{}, err
	}
	return result, nil
}

func (s *service) CompletePractice(ctx context.Context, userID uuid.UUID, req PracticeCompleteRequest) (PracticeCompleteData, error) {
	if err := req.Validate(); err != nil {
		return PracticeCompleteData{}, fmt.Errorf("%w: %v", ErrInvalidPracticeInput, err)
	}

	itemID := req.ItemID
	var shouldAward func(Repository, time.Time) (bool, error)
	if req.CompletionID != nil {
		shouldAward = func(repo Repository, at time.Time) (bool, error) {
			recorder, ok := repo.(interface {
				recordPracticeHistory(context.Context, uuid.UUID, PracticeCompleteRequest, time.Time) (bool, error)
			})
			if !ok {
				return false, fmt.Errorf("pencatat riwayat latihan tidak tersedia")
			}
			inserted, err := recorder.recordPracticeHistory(ctx, userID, req, at)
			// Bunpou still gives XP only after the full exercise.
			return inserted && req.ExerciseType == "", err
		}
	}
	res, err := s.record(ctx, RecordInput{
		UserID:          userID,
		Kind:            req.Kind,
		RefID:           &itemID,
		XP:              XPPracticeComplete,
		DedupByLocalDay: true,
	}, shouldAward)
	if err != nil {
		return PracticeCompleteData{}, err
	}

	return PracticeCompleteData{
		Recorded:      res.Recorded,
		Kind:          req.Kind,
		ItemID:        req.ItemID,
		XPAwarded:     res.XPAwarded,
		TodayXP:       res.TodayXP,
		DailyXPGoal:   res.DailyXPGoal,
		CurrentStreak: res.CurrentStreak,
	}, nil
}

func (s *service) GetToday(ctx context.Context, userID uuid.UUID) (TodaySummary, error) {
	now := s.now()
	var summary TodaySummary

	err := s.execTx(ctx, func(repo Repository) error {
		settings, err := repo.GetUserSettings(ctx, userID)
		if err != nil {
			return err
		}

		localDay, _, _ := LocalDay(now, settings.Timezone)
		state, err := repo.EnsureAndLockStreak(ctx, userID)
		if err != nil {
			return err
		}

		nextState, freezeDays, changed := evaluateStreakState(state, localDay, false)
		if len(freezeDays) > 0 {
			if err := repo.InsertFreezeDays(ctx, userID, freezeDays); err != nil {
				return err
			}
		}
		if changed {
			if err := repo.UpdateStreak(ctx, userID, nextState); err != nil {
				return err
			}
		}

		todayXP, err := repo.SumTodayXP(ctx, userID, localDay)
		if err != nil {
			return err
		}

		activeToday := nextState.LastActiveDay != nil && !dateOnly(*nextState.LastActiveDay).Before(localDay)
		nextFreezeInDays := FreezeMilestoneStep - (nextState.CurrentStreak % FreezeMilestoneStep)

		summary = TodaySummary{
			LocalDay:         localDay.Format("2006-01-02"),
			XPToday:          todayXP,
			DailyXPGoal:      settings.DailyXPGoal,
			GoalMet:          todayXP >= settings.DailyXPGoal,
			CurrentStreak:    nextState.CurrentStreak,
			LongestStreak:    nextState.LongestStreak,
			FreezesAvailable: int(nextState.FreezesAvailable),
			MaxFreezes:       MaxFreezes,
			ActiveToday:      activeToday,
			StreakAtRisk:     !activeToday && nextState.CurrentStreak > 0,
			NextFreezeInDays: nextFreezeInDays,
		}
		return nil
	})
	if err != nil {
		return TodaySummary{}, err
	}
	return summary, nil
}

func (s *service) GetHeatmap(ctx context.Context, userID uuid.UUID, days int) (HeatmapData, error) {
	if days < MinHeatmapDays || days > MaxHeatmapDays {
		return HeatmapData{}, ErrInvalidHeatmapDays
	}

	now := s.now()
	var data HeatmapData

	err := s.execTx(ctx, func(repo Repository) error {
		settings, err := repo.GetUserSettings(ctx, userID)
		if err != nil {
			return err
		}

		localDay, _, _ := LocalDay(now, settings.Timezone)
		state, err := repo.EnsureAndLockStreak(ctx, userID)
		if err != nil {
			return err
		}

		// Run lazy streak/freeze evaluation first so frozen days are up to date before querying.
		nextState, freezeDays, changed := evaluateStreakState(state, localDay, false)
		if len(freezeDays) > 0 {
			if err := repo.InsertFreezeDays(ctx, userID, freezeDays); err != nil {
				return err
			}
		}
		if changed {
			if err := repo.UpdateStreak(ctx, userID, nextState); err != nil {
				return err
			}
		}

		endDate := dateOnly(localDay)
		startDate := endDate.AddDate(0, 0, -(days - 1))

		entries, err := repo.ListHeatmapEntries(ctx, userID, startDate, endDate)
		if err != nil {
			return err
		}
		if entries == nil {
			entries = make([]HeatmapEntry, 0)
		}

		data = HeatmapData{
			StartDate: startDate.Format("2006-01-02"),
			EndDate:   endDate.Format("2006-01-02"),
			Days:      days,
			Entries:   entries,
		}
		return nil
	})
	if err != nil {
		return HeatmapData{}, err
	}
	return data, nil
}

func (s *service) GetLearningProgress(ctx context.Context, userID uuid.UUID) (LearningProgress, error) {
	settings, err := s.repo.GetUserSettings(ctx, userID)
	if err != nil {
		return LearningProgress{}, err
	}
	localDay, _, _ := LocalDay(s.now(), settings.Timezone)
	limit := s.speakingDailyLimit
	if limit <= 0 {
		limit = DefaultSpeakingDailyQuota
	}
	return s.repo.GetLearningProgress(ctx, userID, localDay, limit)
}

// evaluateStreakState evaluates lazy freeze consumption, streak expiration,
// daily streak increment, and 7-day freeze milestone awards deterministically.
func evaluateStreakState(state StreakState, today time.Time, hasNewActivity bool) (next StreakState, freezeDays []time.Time, changed bool) {
	todayDate := dateOnly(today)
	next = state
	if state.LastActiveDay != nil {
		t := dateOnly(*state.LastActiveDay)
		next.LastActiveDay = &t
	}
	if state.StreakAnchoredDay != nil {
		t := dateOnly(*state.StreakAnchoredDay)
		next.StreakAnchoredDay = &t
	}

	// Step 1: Lazy evaluation of missed days since the last anchored day.
	if next.CurrentStreak > 0 {
		anchor := next.StreakAnchoredDay
		if anchor == nil {
			anchor = next.LastActiveDay
		}
		if anchor != nil {
			anchorDate := dateOnly(*anchor)
			gap := int(todayDate.Sub(anchorDate) / (24 * time.Hour))
			if gap >= 2 {
				missedDays := gap - 1
				if int(next.FreezesAvailable) >= missedDays {
					next.FreezesAvailable -= int16(missedDays)
					freezeDays = make([]time.Time, 0, missedDays)
					for i := 1; i <= missedDays; i++ {
						freezeDays = append(freezeDays, anchorDate.AddDate(0, 0, i))
					}
					anchored := todayDate.AddDate(0, 0, -1)
					next.StreakAnchoredDay = &anchored
					changed = true
				} else {
					// Never waste freezes when available freezes cannot cover the entire gap.
					next.CurrentStreak = 0
					next.LastFreezeMilestone = 0
					next.StreakAnchoredDay = nil
					changed = true
				}
			}
		}
	}

	// Step 2: Apply new learning activity on todayDate.
	if hasNewActivity {
		alreadyActiveToday := next.LastActiveDay != nil && !dateOnly(*next.LastActiveDay).Before(todayDate)
		if !alreadyActiveToday {
			if next.CurrentStreak == 0 {
				next.CurrentStreak = 1
				next.LastFreezeMilestone = 0
			} else {
				next.CurrentStreak++
			}
			if next.CurrentStreak > next.LongestStreak {
				next.LongestStreak = next.CurrentStreak
			}
			t1 := todayDate
			t2 := todayDate
			next.LastActiveDay = &t1
			next.StreakAnchoredDay = &t2

			for next.CurrentStreak >= next.LastFreezeMilestone+FreezeMilestoneStep {
				next.LastFreezeMilestone += FreezeMilestoneStep
				if next.FreezesAvailable < MaxFreezes {
					next.FreezesAvailable++
				}
			}
			changed = true
		}
	}

	return next, freezeDays, changed
}
