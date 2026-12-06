package activity

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http/httptest"
	"sort"
	"testing"
	"time"

	"nihon-no-hikari-api/pkg/utils"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

func datePtr(year int, month time.Month, day int) *time.Time {
	t := time.Date(year, month, day, 0, 0, 0, 0, time.UTC)
	return &t
}

func TestLocalDayRolloverAndTimezones(t *testing.T) {
	tests := []struct {
		name           string
		nowUTC         time.Time
		tz             string
		wantLocalDay   string
		wantStartUTC   string
		wantEndUTC     string
	}{
		{
			name:         "WIB before 04:00 belongs to previous day",
			nowUTC:       time.Date(2026, 5, 10, 20, 59, 59, 0, time.UTC), // 2026-05-11 03:59:59 WIB
			tz:           "Asia/Jakarta",
			wantLocalDay: "2026-05-10",
			wantStartUTC: "2026-05-09T21:00:00Z",
			wantEndUTC:   "2026-05-10T21:00:00Z",
		},
		{
			name:         "WIB at exactly 04:00 rolls over to new day",
			nowUTC:       time.Date(2026, 5, 10, 21, 0, 0, 0, time.UTC), // 2026-05-11 04:00:00 WIB
			tz:           "Asia/Jakarta",
			wantLocalDay: "2026-05-11",
			wantStartUTC: "2026-05-10T21:00:00Z",
			wantEndUTC:   "2026-05-11T21:00:00Z",
		},
		{
			name:         "WITA UTC+8 rollover",
			nowUTC:       time.Date(2026, 5, 10, 19, 30, 0, 0, time.UTC), // 2026-05-11 03:30:00 WITA
			tz:           "Asia/Makassar",
			wantLocalDay: "2026-05-10",
			wantStartUTC: "2026-05-09T20:00:00Z",
			wantEndUTC:   "2026-05-10T20:00:00Z",
		},
		{
			name:         "JST UTC+9 after 04:00",
			nowUTC:       time.Date(2026, 5, 10, 19, 0, 0, 0, time.UTC), // 2026-05-11 04:00:00 JST
			tz:           "Asia/Tokyo",
			wantLocalDay: "2026-05-11",
			wantStartUTC: "2026-05-10T19:00:00Z",
			wantEndUTC:   "2026-05-11T19:00:00Z",
		},
		{
			name:         "UTC before 04:00",
			nowUTC:       time.Date(2026, 5, 10, 3, 59, 0, 0, time.UTC),
			tz:           "UTC",
			wantLocalDay: "2026-05-09",
			wantStartUTC: "2026-05-09T04:00:00Z",
			wantEndUTC:   "2026-05-10T04:00:00Z",
		},
		{
			name:         "Invalid timezone falls back to Asia/Jakarta",
			nowUTC:       time.Date(2026, 5, 10, 21, 0, 0, 0, time.UTC),
			tz:           "Invalid/Zone",
			wantLocalDay: "2026-05-11",
			wantStartUTC: "2026-05-10T21:00:00Z",
			wantEndUTC:   "2026-05-11T21:00:00Z",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			localDate, startUTC, endUTC := LocalDay(tt.nowUTC, tt.tz)
			if got := localDate.Format("2006-01-02"); got != tt.wantLocalDay {
				t.Fatalf("localDay = %s, want %s", got, tt.wantLocalDay)
			}
			if got := startUTC.Format(time.RFC3339); got != tt.wantStartUTC {
				t.Fatalf("dayStartUTC = %s, want %s", got, tt.wantStartUTC)
			}
			if got := endUTC.Format(time.RFC3339); got != tt.wantEndUTC {
				t.Fatalf("dayEndUTC = %s, want %s", got, tt.wantEndUTC)
			}
			if tt.nowUTC.Before(startUTC) || !tt.nowUTC.Before(endUTC) {
				t.Fatalf("nowUTC %s not inside [%s, %s)", tt.nowUTC, startUTC, endUTC)
			}
		})
	}
}

func TestEvaluateStreakState(t *testing.T) {
	may := func(d int) time.Time { return time.Date(2026, 5, d, 0, 0, 0, 0, time.UTC) }

	t.Run("first ever activity starts streak at 1", func(t *testing.T) {
		next, freezes, changed := evaluateStreakState(StreakState{}, may(10), true)
		if !changed || len(freezes) != 0 {
			t.Fatalf("changed=%v freezes=%v", changed, freezes)
		}
		if next.CurrentStreak != 1 || next.LongestStreak != 1 {
			t.Fatalf("streak=%d longest=%d; want 1/1", next.CurrentStreak, next.LongestStreak)
		}
		if next.LastActiveDay == nil || !next.LastActiveDay.Equal(may(10)) {
			t.Fatalf("lastActive=%v", next.LastActiveDay)
		}
	})

	t.Run("second activity on same day does not double increment", func(t *testing.T) {
		state := StreakState{
			CurrentStreak:     3,
			LongestStreak:     5,
			LastActiveDay:     datePtr(2026, 5, 10),
			StreakAnchoredDay: datePtr(2026, 5, 10),
		}
		next, freezes, changed := evaluateStreakState(state, may(10), true)
		if changed || len(freezes) != 0 || next.CurrentStreak != 3 {
			t.Fatalf("unexpected change: next=%+v freezes=%v changed=%v", next, freezes, changed)
		}
	})

	t.Run("consecutive day increments streak and awards freeze at day 7", func(t *testing.T) {
		state := StreakState{
			CurrentStreak:       6,
			LongestStreak:       6,
			LastActiveDay:       datePtr(2026, 5, 9),
			StreakAnchoredDay:   datePtr(2026, 5, 9),
			FreezesAvailable:    0,
			LastFreezeMilestone: 0,
		}
		next, freezes, changed := evaluateStreakState(state, may(10), true)
		if !changed || len(freezes) != 0 {
			t.Fatalf("changed=%v freezes=%v", changed, freezes)
		}
		if next.CurrentStreak != 7 || next.LongestStreak != 7 || next.FreezesAvailable != 1 || next.LastFreezeMilestone != 7 {
			t.Fatalf("unexpected milestone state: %+v", next)
		}
	})

	t.Run("milestone caps freezes at 2 while advancing milestone", func(t *testing.T) {
		state := StreakState{
			CurrentStreak:       20,
			LongestStreak:       20,
			LastActiveDay:       datePtr(2026, 5, 9),
			StreakAnchoredDay:   datePtr(2026, 5, 9),
			FreezesAvailable:    2,
			LastFreezeMilestone: 14,
		}
		next, _, changed := evaluateStreakState(state, may(10), true)
		if !changed || next.CurrentStreak != 21 || next.FreezesAvailable != 2 || next.LastFreezeMilestone != 21 {
			t.Fatalf("unexpected capped milestone state: %+v", next)
		}
	})

	t.Run("missed 1 day consumes 1 freeze lazily on read and anchors yesterday", func(t *testing.T) {
		state := StreakState{
			CurrentStreak:       8,
			LongestStreak:       8,
			LastActiveDay:       datePtr(2026, 5, 8),
			StreakAnchoredDay:   datePtr(2026, 5, 8),
			FreezesAvailable:    1,
			LastFreezeMilestone: 7,
		}
		next, freezes, changed := evaluateStreakState(state, may(10), false)
		if !changed || next.CurrentStreak != 8 || next.FreezesAvailable != 0 {
			t.Fatalf("unexpected freeze state: %+v changed=%v", next, changed)
		}
		if len(freezes) != 1 || !freezes[0].Equal(may(9)) {
			t.Fatalf("freezeDays=%v; want [2026-05-09]", freezes)
		}
		if next.StreakAnchoredDay == nil || !next.StreakAnchoredDay.Equal(may(9)) {
			t.Fatalf("anchored=%v; want 2026-05-09", next.StreakAnchoredDay)
		}
		if next.LastActiveDay == nil || !next.LastActiveDay.Equal(may(8)) {
			t.Fatalf("lastActive should stay 2026-05-08, got %v", next.LastActiveDay)
		}
	})

	t.Run("missed 2 days consumes 2 freezes", func(t *testing.T) {
		state := StreakState{
			CurrentStreak:       14,
			LongestStreak:       14,
			LastActiveDay:       datePtr(2026, 5, 7),
			StreakAnchoredDay:   datePtr(2026, 5, 7),
			FreezesAvailable:    2,
			LastFreezeMilestone: 14,
		}
		next, freezes, changed := evaluateStreakState(state, may(10), true)
		if !changed || next.CurrentStreak != 15 || next.LongestStreak != 15 || next.FreezesAvailable != 0 {
			t.Fatalf("unexpected 2-freeze state: %+v", next)
		}
		if len(freezes) != 2 || !freezes[0].Equal(may(8)) || !freezes[1].Equal(may(9)) {
			t.Fatalf("freezeDays=%v; want [May 8, May 9]", freezes)
		}
	})

	t.Run("missed 2 days with only 1 freeze breaks streak without wasting the freeze", func(t *testing.T) {
		state := StreakState{
			CurrentStreak:       10,
			LongestStreak:       12,
			LastActiveDay:       datePtr(2026, 5, 7),
			StreakAnchoredDay:   datePtr(2026, 5, 7),
			FreezesAvailable:    1,
			LastFreezeMilestone: 7,
		}
		next, freezes, changed := evaluateStreakState(state, may(10), false)
		if !changed || len(freezes) != 0 {
			t.Fatalf("changed=%v freezes=%v", changed, freezes)
		}
		if next.CurrentStreak != 0 || next.LongestStreak != 12 || next.FreezesAvailable != 1 || next.LastFreezeMilestone != 0 {
			t.Fatalf("freeze must not be wasted when streak breaks: %+v", next)
		}
	})

	t.Run("activity after broken streak restarts at 1 and keeps unspent freeze", func(t *testing.T) {
		state := StreakState{
			CurrentStreak:       10,
			LongestStreak:       12,
			LastActiveDay:       datePtr(2026, 5, 7),
			StreakAnchoredDay:   datePtr(2026, 5, 7),
			FreezesAvailable:    1,
			LastFreezeMilestone: 7,
		}
		next, freezes, changed := evaluateStreakState(state, may(10), true)
		if !changed || len(freezes) != 0 {
			t.Fatalf("changed=%v freezes=%v", changed, freezes)
		}
		if next.CurrentStreak != 1 || next.LongestStreak != 12 || next.FreezesAvailable != 1 || next.LastFreezeMilestone != 0 {
			t.Fatalf("unexpected restarted streak state: %+v", next)
		}
	})
}

type mockActivityRepo struct {
	settings   map[uuid.UUID]UserSettings
	streaks    map[uuid.UUID]StreakState
	freezeDays map[uuid.UUID][]string
	events     map[string]struct {
		userID   uuid.UUID
		kind     string
		refID    *uuid.UUID
		localDay string
		xp       int16
	}
	progress         map[uuid.UUID]LearningProgress
	lastProgressDay  string
	lastProgressLim  int
}

func newMockActivityRepo() *mockActivityRepo {
	return &mockActivityRepo{
		settings:   make(map[uuid.UUID]UserSettings),
		streaks:    make(map[uuid.UUID]StreakState),
		freezeDays: make(map[uuid.UUID][]string),
		progress:   make(map[uuid.UUID]LearningProgress),
		events: make(map[string]struct {
			userID   uuid.UUID
			kind     string
			refID    *uuid.UUID
			localDay string
			xp       int16
		}),
	}
}

func (m *mockActivityRepo) UseTx(pgx.Tx) Repository { return m }

func (m *mockActivityRepo) GetUserSettings(_ context.Context, userID uuid.UUID) (UserSettings, error) {
	s, ok := m.settings[userID]
	if !ok {
		return UserSettings{}, utils.ErrUserNotFound
	}
	return s, nil
}

func (m *mockActivityRepo) EnsureAndLockStreak(_ context.Context, userID uuid.UUID) (StreakState, error) {
	return m.streaks[userID], nil
}

func (m *mockActivityRepo) UpdateStreak(_ context.Context, userID uuid.UUID, state StreakState) error {
	m.streaks[userID] = state
	return nil
}

func (m *mockActivityRepo) InsertFreezeDays(_ context.Context, userID uuid.UUID, days []time.Time) error {
	for _, d := range days {
		m.freezeDays[userID] = append(m.freezeDays[userID], dateOnly(d).Format("2006-01-02"))
	}
	return nil
}

func (m *mockActivityRepo) HasEventByKindAndRef(_ context.Context, userID uuid.UUID, kind string, refID uuid.UUID) (bool, error) {
	for _, e := range m.events {
		if e.userID == userID && e.kind == kind && e.refID != nil && *e.refID == refID {
			return true, nil
		}
	}
	return false, nil
}

func (m *mockActivityRepo) InsertEventIfNotExists(_ context.Context, _ uuid.UUID, userID uuid.UUID, kind string, refID *uuid.UUID, xp int16, localDay time.Time, idempotencyKey string, _ time.Time) (bool, error) {
	k := userID.String() + "|" + idempotencyKey
	if _, exists := m.events[k]; exists {
		return false, nil
	}
	var copiedRef *uuid.UUID
	if refID != nil {
		id := *refID
		copiedRef = &id
	}
	m.events[k] = struct {
		userID   uuid.UUID
		kind     string
		refID    *uuid.UUID
		localDay string
		xp       int16
	}{userID: userID, kind: kind, refID: copiedRef, localDay: dateOnly(localDay).Format("2006-01-02"), xp: xp}
	return true, nil
}

func (m *mockActivityRepo) SumTodayXP(_ context.Context, userID uuid.UUID, localDay time.Time) (int, error) {
	dayStr := dateOnly(localDay).Format("2006-01-02")
	total := 0
	for _, e := range m.events {
		if e.userID == userID && e.localDay == dayStr {
			total += int(e.xp)
		}
	}
	return total, nil
}

func (m *mockActivityRepo) ListHeatmapEntries(_ context.Context, userID uuid.UUID, startDate, endDate time.Time) ([]HeatmapEntry, error) {
	startStr := dateOnly(startDate).Format("2006-01-02")
	endStr := dateOnly(endDate).Format("2006-01-02")

	byDay := make(map[string]*HeatmapEntry)
	for _, e := range m.events {
		if e.userID != userID || e.localDay < startStr || e.localDay > endStr {
			continue
		}
		entry, ok := byDay[e.localDay]
		if !ok {
			entry = &HeatmapEntry{Date: e.localDay}
			byDay[e.localDay] = entry
		}
		entry.XP += int(e.xp)
		entry.EventCount++
		if e.kind == KindBackfill {
			entry.HasBackfill = true
		}
	}
	for _, d := range m.freezeDays[userID] {
		if d < startStr || d > endStr {
			continue
		}
		entry, ok := byDay[d]
		if !ok {
			entry = &HeatmapEntry{Date: d}
			byDay[d] = entry
		}
		entry.Frozen = true
	}

	entries := make([]HeatmapEntry, 0, len(byDay))
	for _, entry := range byDay {
		entries = append(entries, *entry)
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Date < entries[j].Date })
	return entries, nil
}

func (m *mockActivityRepo) GetLearningProgress(_ context.Context, userID uuid.UUID, localDay time.Time, speakingDailyLimit int) (LearningProgress, error) {
	m.lastProgressDay = localDay.Format("2006-01-02")
	m.lastProgressLim = speakingDailyLimit
	p := m.progress[userID]
	p.Speaking.DailyQuotaLimit = speakingDailyLimit
	return p, nil
}

func TestActivityServiceRecordAndGetToday(t *testing.T) {
	repo := newMockActivityRepo()
	userID := uuid.New()
	lessonID := uuid.New()
	repo.settings[userID] = UserSettings{Timezone: "Asia/Jakarta", DailyXPGoal: 20}

	now := time.Date(2026, 5, 10, 10, 0, 0, 0, time.UTC) // 17:00 WIB on 2026-05-10
	svc := &service{repo: repo, clock: func() time.Time { return now }}

	// Record lesson completion with DedupByLocalDay
	res1, err := svc.Record(context.Background(), RecordInput{
		UserID:          userID,
		Kind:            KindLessonComplete,
		RefID:           &lessonID,
		XP:              XPLessonComplete,
		DedupByLocalDay: true,
	})
	if err != nil {
		t.Fatalf("Record() error = %v", err)
	}
	if !res1.Recorded || res1.XPAwarded != 10 || res1.TodayXP != 10 || res1.CurrentStreak != 1 {
		t.Fatalf("unexpected res1: %+v", res1)
	}

	// Duplicate same day must not double award XP
	res2, err := svc.Record(context.Background(), RecordInput{
		UserID:          userID,
		Kind:            KindLessonComplete,
		RefID:           &lessonID,
		XP:              XPLessonComplete,
		DedupByLocalDay: true,
	})
	if err != nil {
		t.Fatalf("duplicate Record() error = %v", err)
	}
	if res2.Recorded || res2.XPAwarded != 0 || res2.TodayXP != 10 || res2.CurrentStreak != 1 {
		t.Fatalf("unexpected res2: %+v", res2)
	}

	// Quiz attempt adds another 10 XP -> meets 20 XP goal
	quizID := uuid.New()
	res3, err := svc.Record(context.Background(), RecordInput{
		UserID:          userID,
		Kind:            KindQuizAttempt,
		RefID:           &quizID,
		XP:              XPQuizAttempt,
		DedupByLocalDay: true,
	})
	if err != nil {
		t.Fatalf("quiz Record() error = %v", err)
	}
	if !res3.Recorded || res3.TodayXP != 20 || res3.CurrentStreak != 1 {
		t.Fatalf("unexpected res3: %+v", res3)
	}

	today, err := svc.GetToday(context.Background(), userID)
	if err != nil {
		t.Fatalf("GetToday() error = %v", err)
	}
	if today.LocalDay != "2026-05-10" || today.XPToday != 20 || !today.GoalMet || !today.ActiveToday || today.StreakAtRisk || today.NextFreezeInDays != 6 {
		t.Fatalf("unexpected today summary: %+v", today)
	}

	// Next day before activity: streak_at_risk should be true
	now = now.Add(24 * time.Hour)
	tomorrow, err := svc.GetToday(context.Background(), userID)
	if err != nil {
		t.Fatalf("GetToday() tomorrow error = %v", err)
	}
	if tomorrow.LocalDay != "2026-05-11" || tomorrow.XPToday != 0 || tomorrow.GoalMet || tomorrow.ActiveToday || !tomorrow.StreakAtRisk || tomorrow.CurrentStreak != 1 {
		t.Fatalf("unexpected tomorrow summary: %+v", tomorrow)
	}
}

type testAuth struct{ userID uuid.UUID }

func (a testAuth) AuthMiddleware() fiber.Handler {
	return func(c fiber.Ctx) error {
		if c.Get("Authorization") == "" {
			return c.Status(fiber.StatusUnauthorized).JSON(utils.ErrorRes{Success: false, Error: "pengguna tidak terautentikasi"})
		}
		c.Locals(utils.UserIDKey, a.userID)
		return c.Next()
	}
}
func (a testAuth) RequireRole(string) fiber.Handler { return func(c fiber.Ctx) error { return c.Next() } }
func (a testAuth) InvalidateSession(uuid.UUID)      {}
func (a testAuth) InvalidateUser(uuid.UUID)         {}

func TestActivityHandlerGetToday(t *testing.T) {
	userID := uuid.New()
	repo := newMockActivityRepo()
	repo.settings[userID] = UserSettings{Timezone: "Asia/Jakarta", DailyXPGoal: 20}
	svc := &service{repo: repo, clock: func() time.Time { return time.Date(2026, 5, 10, 12, 0, 0, 0, time.UTC) }}

	app := fiber.New()
	NewHandler(svc, testAuth{userID: userID}).RegisterRoutes(app)

	t.Run("unauthorized returns 401", func(t *testing.T) {
		req := httptest.NewRequest("GET", "/api/v1/activity/today", nil)
		res, err := app.Test(req)
		if err != nil {
			t.Fatal(err)
		}
		if res.StatusCode != fiber.StatusUnauthorized {
			t.Fatalf("status=%d; want 401", res.StatusCode)
		}
	})

	t.Run("authorized returns 200 with contract fields", func(t *testing.T) {
		req := httptest.NewRequest("GET", "/api/v1/activity/today", nil)
		req.Header.Set("Authorization", "Bearer token")
		res, err := app.Test(req)
		if err != nil {
			t.Fatal(err)
		}
		if res.StatusCode != fiber.StatusOK {
			t.Fatalf("status=%d; want 200", res.StatusCode)
		}
		var body TodayResponse
		if err := json.NewDecoder(res.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if !body.Success || body.Data.LocalDay != "2026-05-10" || body.Data.DailyXPGoal != 20 || body.Data.MaxFreezes != 2 || body.Data.NextFreezeInDays != 7 {
			t.Fatalf("unexpected response: %+v", body)
		}
	})
}

func TestActivityServiceAndHandlerHeatmap(t *testing.T) {
	userID := uuid.New()
	repo := newMockActivityRepo()
	repo.settings[userID] = UserSettings{Timezone: "Asia/Jakarta", DailyXPGoal: 20}
	// User had a 7-day streak anchored on 2026-05-08 with 1 freeze available; today is 2026-05-10 (missed 2026-05-09).
	repo.streaks[userID] = StreakState{
		CurrentStreak:       7,
		LongestStreak:       7,
		LastActiveDay:       datePtr(2026, 5, 8),
		StreakAnchoredDay:   datePtr(2026, 5, 8),
		FreezesAvailable:    1,
		LastFreezeMilestone: 7,
	}
	_, _ = repo.InsertEventIfNotExists(context.Background(), uuid.New(), userID, KindBackfill, nil, 0, time.Date(2026, 5, 5, 0, 0, 0, 0, time.UTC), "bf-1", time.Date(2026, 5, 5, 10, 0, 0, 0, time.UTC))
	_, _ = repo.InsertEventIfNotExists(context.Background(), uuid.New(), userID, KindLessonComplete, nil, 10, time.Date(2026, 5, 8, 0, 0, 0, 0, time.UTC), "ev-1", time.Date(2026, 5, 8, 10, 0, 0, 0, time.UTC))

	now := time.Date(2026, 5, 10, 10, 0, 0, 0, time.UTC)
	svc := &service{repo: repo, clock: func() time.Time { return now }}

	app := fiber.New()
	NewHandler(svc, testAuth{userID: userID}).RegisterRoutes(app)

	t.Run("invalid days query returns 400", func(t *testing.T) {
		for _, q := range []string{"days=0", "days=366", "days=-5", "days=abc"} {
			req := httptest.NewRequest("GET", "/api/v1/activity/heatmap?"+q, nil)
			req.Header.Set("Authorization", "Bearer token")
			res, err := app.Test(req)
			if err != nil {
				t.Fatal(err)
			}
			if res.StatusCode != fiber.StatusBadRequest {
				t.Fatalf("query %s: status=%d; want 400", q, res.StatusCode)
			}
		}
	})

	t.Run("valid heatmap evaluates lazy freeze first and returns sorted entries", func(t *testing.T) {
		req := httptest.NewRequest("GET", "/api/v1/activity/heatmap?days=10", nil)
		req.Header.Set("Authorization", "Bearer token")
		res, err := app.Test(req)
		if err != nil {
			t.Fatal(err)
		}
		if res.StatusCode != fiber.StatusOK {
			t.Fatalf("status=%d; want 200", res.StatusCode)
		}
		var body HeatmapResponse
		if err := json.NewDecoder(res.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if !body.Success || body.Data.Days != 10 || body.Data.StartDate != "2026-05-01" || body.Data.EndDate != "2026-05-10" {
			t.Fatalf("unexpected range metadata: %+v", body.Data)
		}
		if len(body.Data.Entries) != 3 {
			t.Fatalf("expected 3 entries (backfill, active, lazy freeze), got %+v", body.Data.Entries)
		}
		if body.Data.Entries[0].Date != "2026-05-05" || !body.Data.Entries[0].HasBackfill || body.Data.Entries[0].XP != 0 {
			t.Fatalf("unexpected entry[0]: %+v", body.Data.Entries[0])
		}
		if body.Data.Entries[1].Date != "2026-05-08" || body.Data.Entries[1].XP != 10 || body.Data.Entries[1].EventCount != 1 {
			t.Fatalf("unexpected entry[1]: %+v", body.Data.Entries[1])
		}
		if body.Data.Entries[2].Date != "2026-05-09" || !body.Data.Entries[2].Frozen || body.Data.Entries[2].XP != 0 {
			t.Fatalf("unexpected lazy freeze entry[2]: %+v", body.Data.Entries[2])
		}
	})

	t.Run("default days is 365", func(t *testing.T) {
		req := httptest.NewRequest("GET", "/api/v1/activity/heatmap", nil)
		req.Header.Set("Authorization", "Bearer token")
		res, err := app.Test(req)
		if err != nil {
			t.Fatal(err)
		}
		var body HeatmapResponse
		if err := json.NewDecoder(res.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if body.Data.Days != 365 || body.Data.StartDate != "2025-05-11" || body.Data.EndDate != "2026-05-10" {
			t.Fatalf("unexpected 365-day range: %+v", body.Data)
		}
	})
}

func TestActivityServiceRecordOncePerRef(t *testing.T) {
	repo := newMockActivityRepo()
	userID := uuid.New()
	repo.settings[userID] = UserSettings{Timezone: "Asia/Jakarta", DailyXPGoal: 20}

	now := time.Date(2026, 5, 10, 10, 0, 0, 0, time.UTC)
	svc := &service{repo: repo, clock: func() time.Time { return now }}

	t.Run("requires non-nil RefID", func(t *testing.T) {
		if _, err := svc.Record(context.Background(), RecordInput{
			UserID:     userID,
			Kind:       KindLessonComplete,
			XP:         XPLessonComplete,
			OncePerRef: true,
		}); err != ErrInvalidRefID {
			t.Fatalf("nil RefID err = %v; want %v", err, ErrInvalidRefID)
		}

		nilID := uuid.Nil
		if _, err := svc.Record(context.Background(), RecordInput{
			UserID:     userID,
			Kind:       KindLessonComplete,
			RefID:      &nilID,
			XP:         XPLessonComplete,
			OncePerRef: true,
		}); err != ErrInvalidRefID {
			t.Fatalf("uuid.Nil RefID err = %v; want %v", err, ErrInvalidRefID)
		}
	})

	t.Run("awards XP once per lifetime across days", func(t *testing.T) {
		lessonID := uuid.New()
		r1, err := svc.Record(context.Background(), RecordInput{
			UserID:     userID,
			Kind:       KindLessonComplete,
			RefID:      &lessonID,
			XP:         XPLessonComplete,
			OncePerRef: true,
		})
		if err != nil {
			t.Fatalf("first Record() error = %v", err)
		}
		if !r1.Recorded || r1.XPAwarded != 10 || r1.TodayXP != 10 || r1.CurrentStreak != 1 {
			t.Fatalf("unexpected r1: %+v", r1)
		}
		expectedKey := userID.String() + "|lesson_complete:" + lessonID.String()
		if _, ok := repo.events[expectedKey]; !ok {
			t.Fatalf("expected lifetime key %q in events", expectedKey)
		}

		// Same day retry -> 0 XP
		r2, err := svc.Record(context.Background(), RecordInput{
			UserID:     userID,
			Kind:       KindLessonComplete,
			RefID:      &lessonID,
			XP:         XPLessonComplete,
			OncePerRef: true,
		})
		if err != nil {
			t.Fatalf("same-day Record() error = %v", err)
		}
		if r2.Recorded || r2.XPAwarded != 0 || r2.TodayXP != 10 {
			t.Fatalf("unexpected r2: %+v", r2)
		}

		// Next day -> still 0 XP
		now = now.Add(24 * time.Hour)
		r3, err := svc.Record(context.Background(), RecordInput{
			UserID:     userID,
			Kind:       KindLessonComplete,
			RefID:      &lessonID,
			XP:         XPLessonComplete,
			OncePerRef: true,
		})
		if err != nil {
			t.Fatalf("next-day Record() error = %v", err)
		}
		if r3.Recorded || r3.XPAwarded != 0 || r3.TodayXP != 0 {
			t.Fatalf("unexpected r3: %+v", r3)
		}
	})

	t.Run("legacy daily-key row blocks duplicate lifetime XP", func(t *testing.T) {
		legacyLessonID := uuid.New()
		_, err := repo.InsertEventIfNotExists(
			context.Background(),
			uuid.New(),
			userID,
			KindLessonComplete,
			&legacyLessonID,
			XPLessonComplete,
			time.Date(2026, 5, 9, 0, 0, 0, 0, time.UTC),
			"lesson_complete:"+legacyLessonID.String()+":2026-05-09",
			time.Date(2026, 5, 9, 10, 0, 0, 0, time.UTC),
		)
		if err != nil {
			t.Fatal(err)
		}

		res, err := svc.Record(context.Background(), RecordInput{
			UserID:     userID,
			Kind:       KindLessonComplete,
			RefID:      &legacyLessonID,
			XP:         XPLessonComplete,
			OncePerRef: true,
		})
		if err != nil {
			t.Fatalf("legacy Record() error = %v", err)
		}
		if res.Recorded || res.XPAwarded != 0 {
			t.Fatalf("expected legacy row to block XP, got %+v", res)
		}
	})
}

func TestActivityServiceAndHandlerCompletePractice(t *testing.T) {
	userID := uuid.New()
	repo := newMockActivityRepo()
	repo.settings[userID] = UserSettings{Timezone: "Asia/Jakarta", DailyXPGoal: 20}

	// 2026-05-10 10:00 UTC = 2026-05-10 17:00 WIB -> local_day 2026-05-10
	now := time.Date(2026, 5, 10, 10, 0, 0, 0, time.UTC)
	svc := &service{repo: repo, clock: func() time.Time { return now }}

	app := fiber.New()
	NewHandler(svc, testAuth{userID: userID}).RegisterRoutes(app)

	t.Run("unauthorized returns 401", func(t *testing.T) {
		body, _ := json.Marshal(PracticeCompleteRequest{
			Kind:   KindKanjiPractice,
			ItemID: uuid.New(),
		})
		res, err := app.Test(httptest.NewRequest("POST", "/api/v1/practice/complete", bytes.NewReader(body)))
		if err != nil {
			t.Fatal(err)
		}
		if res.StatusCode != fiber.StatusUnauthorized {
			t.Fatalf("status=%d; want 401", res.StatusCode)
		}
	})

	t.Run("invalid kind, listening_attempt, or nil item_id returns 400", func(t *testing.T) {
		badCases := []PracticeCompleteRequest{
			{Kind: "unknown", ItemID: uuid.New()},
			{Kind: KindLessonComplete, ItemID: uuid.New()},
			{Kind: KindListeningAttempt, ItemID: uuid.New()},
			{Kind: KindKanjiPractice, ItemID: uuid.Nil},
		}
		for _, tc := range badCases {
			body, _ := json.Marshal(tc)
			req := httptest.NewRequest("POST", "/api/v1/practice/complete", bytes.NewReader(body))
			req.Header.Set("Authorization", "Bearer token")
			req.Header.Set("Content-Type", "application/json")
			res, err := app.Test(req)
			if err != nil {
				t.Fatal(err)
			}
			if res.StatusCode != fiber.StatusBadRequest {
				t.Fatalf("case %+v: status=%d; want 400", tc, res.StatusCode)
			}
		}
	})

	t.Run("awards 2 XP idempotently per kind:item:local_day with 04:00 rollover and updates streak", func(t *testing.T) {
		itemID := uuid.New()
		body, _ := json.Marshal(PracticeCompleteRequest{
			Kind:   KindKanjiPractice,
			ItemID: itemID,
		})

		// First completion on 2026-05-10 WIB -> +2 XP, streak 1
		req1 := httptest.NewRequest("POST", "/api/v1/practice/complete", bytes.NewReader(body))
		req1.Header.Set("Authorization", "Bearer token")
		req1.Header.Set("Content-Type", "application/json")
		res1, err := app.Test(req1)
		if err != nil {
			t.Fatal(err)
		}
		if res1.StatusCode != fiber.StatusOK {
			t.Fatalf("status=%d; want 200", res1.StatusCode)
		}
		var out1 PracticeCompleteResponse
		if err := json.NewDecoder(res1.Body).Decode(&out1); err != nil {
			t.Fatal(err)
		}
		if !out1.Success || !out1.Data.Recorded || out1.Data.Kind != KindKanjiPractice || out1.Data.ItemID != itemID || out1.Data.XPAwarded != 2 || out1.Data.TodayXP != 2 || out1.Data.DailyXPGoal != 20 || out1.Data.CurrentStreak != 1 {
			t.Fatalf("unexpected out1: %+v", out1)
		}
		expectedKey := userID.String() + "|kanji_practice:" + itemID.String() + ":2026-05-10"
		if _, ok := repo.events[expectedKey]; !ok {
			t.Fatalf("expected idempotency key %q in repo events", expectedKey)
		}

		// Repeat before 04:00 WIB rollover (2026-05-10 20:30 UTC = 2026-05-11 03:30 WIB -> still 2026-05-10) -> 0 XP
		now = time.Date(2026, 5, 10, 20, 30, 0, 0, time.UTC)
		req2 := httptest.NewRequest("POST", "/api/v1/practice/complete", bytes.NewReader(body))
		req2.Header.Set("Authorization", "Bearer token")
		req2.Header.Set("Content-Type", "application/json")
		res2, err := app.Test(req2)
		if err != nil {
			t.Fatal(err)
		}
		var out2 PracticeCompleteResponse
		if err := json.NewDecoder(res2.Body).Decode(&out2); err != nil {
			t.Fatal(err)
		}
		if !out2.Success || out2.Data.Recorded || out2.Data.XPAwarded != 0 || out2.Data.TodayXP != 2 || out2.Data.CurrentStreak != 1 {
			t.Fatalf("pre-rollover duplicate must return 0 XP: %+v", out2)
		}

		// All other 3 practice kinds work on same day independently
		for idx, kind := range []string{KindGrammarPractice, KindReadingComplete, KindSpeakingPractice} {
			otherBody, _ := json.Marshal(PracticeCompleteRequest{Kind: kind, ItemID: itemID})
			reqOther := httptest.NewRequest("POST", "/api/v1/practice/complete", bytes.NewReader(otherBody))
			reqOther.Header.Set("Authorization", "Bearer token")
			reqOther.Header.Set("Content-Type", "application/json")
			resOther, err := app.Test(reqOther)
			if err != nil {
				t.Fatal(err)
			}
			var outOther PracticeCompleteResponse
			if err := json.NewDecoder(resOther.Body).Decode(&outOther); err != nil {
				t.Fatal(err)
			}
			wantToday := 2 + (idx+1)*2
			if !outOther.Success || !outOther.Data.Recorded || outOther.Data.XPAwarded != 2 || outOther.Data.TodayXP != wantToday {
				t.Fatalf("kind %s failed: %+v", kind, outOther)
			}
		}

		// At 04:00 WIB rollover (2026-05-10 21:00 UTC = 2026-05-11 04:00 WIB -> 2026-05-11) -> +2 XP, streak 2
		now = time.Date(2026, 5, 10, 21, 0, 0, 0, time.UTC)
		req3 := httptest.NewRequest("POST", "/api/v1/practice/complete", bytes.NewReader(body))
		req3.Header.Set("Authorization", "Bearer token")
		req3.Header.Set("Content-Type", "application/json")
		res3, err := app.Test(req3)
		if err != nil {
			t.Fatal(err)
		}
		var out3 PracticeCompleteResponse
		if err := json.NewDecoder(res3.Body).Decode(&out3); err != nil {
			t.Fatal(err)
		}
		if !out3.Success || !out3.Data.Recorded || out3.Data.XPAwarded != 2 || out3.Data.TodayXP != 2 || out3.Data.CurrentStreak != 2 {
			t.Fatalf("post-rollover completion should award 2 XP and increment streak to 2: %+v", out3)
		}
	})

	t.Run("Record accepts listening_attempt kind for server-side scoring", func(t *testing.T) {
		setID := uuid.New()
		res, err := svc.Record(context.Background(), RecordInput{
			UserID:          userID,
			Kind:            KindListeningAttempt,
			RefID:           &setID,
			XP:              XPPracticeComplete,
			DedupByLocalDay: true,
		})
		if err != nil || !res.Recorded || res.XPAwarded != 2 {
			t.Fatalf("Record(listening_attempt) failed: res=%+v err=%v", res, err)
		}
	})
}

func TestActivityLearningProgressHandler(t *testing.T) {
	repo := newMockActivityRepo()
	userID := uuid.New()
	repo.settings[userID] = UserSettings{Timezone: "Asia/Jakarta", DailyXPGoal: 20}
	repo.progress[userID] = LearningProgress{
		Kotoba:    KotobaProgress{EnrolledCards: 40, MasteredCards: 12},
		Kanji:     KanjiProgress{EnrolledCards: 20, MasteredCards: 5, TotalPublished: 80},
		Grammar:   GrammarProgress{EnrolledCards: 15, MasteredCards: 4, TotalPublished: 30},
		Reading:   ReadingProgress{CompletedCount: 3, TotalPublished: 10},
		Listening: ListeningProgress{CompletedSets: 2, TotalPublishedSets: 8},
		Speaking:  SpeakingProgress{PracticedItems: 14, AverageBestScore: 84.2, DailyQuotaUsed: 3},
	}

	// 2026-05-10 20:30 UTC = 2026-05-11 03:30 WIB -> local_day 2026-05-10
	now := time.Date(2026, 5, 10, 20, 30, 0, 0, time.UTC)
	svc := &service{repo: repo, clock: func() time.Time { return now }, speakingDailyLimit: 60}
	h := NewHandler(svc, testAuth{userID: userID})

	app := fiber.New()
	h.RegisterRoutes(app)

	t.Run("requires auth", func(t *testing.T) {
		res, err := app.Test(httptest.NewRequest("GET", "/api/v1/activity/learning-progress", nil))
		if err != nil {
			t.Fatal(err)
		}
		if res.StatusCode != fiber.StatusUnauthorized {
			t.Fatalf("status=%d, want 401", res.StatusCode)
		}
	})

	t.Run("returns aggregated module progress with user local_day and configured quota limit", func(t *testing.T) {
		req := httptest.NewRequest("GET", "/api/v1/activity/learning-progress", nil)
		req.Header.Set("Authorization", "Bearer token")
		res, err := app.Test(req)
		if err != nil {
			t.Fatal(err)
		}
		if res.StatusCode != fiber.StatusOK {
			t.Fatalf("status=%d, want 200", res.StatusCode)
		}
		var out LearningProgressResponse
		if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
			t.Fatal(err)
		}
		if !out.Success ||
			out.Data.Kotoba.EnrolledCards != 40 || out.Data.Kotoba.MasteredCards != 12 ||
			out.Data.Kanji.TotalPublished != 80 ||
			out.Data.Grammar.TotalPublished != 30 ||
			out.Data.Reading.CompletedCount != 3 || out.Data.Reading.TotalPublished != 10 ||
			out.Data.Listening.CompletedSets != 2 || out.Data.Listening.TotalPublishedSets != 8 ||
			out.Data.Speaking.PracticedItems != 14 || out.Data.Speaking.AverageBestScore != 84.2 ||
			out.Data.Speaking.DailyQuotaUsed != 3 || out.Data.Speaking.DailyQuotaLimit != 60 {
			t.Fatalf("unexpected progress payload: %+v", out)
		}
		if repo.lastProgressDay != "2026-05-10" || repo.lastProgressLim != 60 {
			t.Fatalf("unexpected localDay/limit passed to repo: day=%q lim=%d", repo.lastProgressDay, repo.lastProgressLim)
		}
	})
}
