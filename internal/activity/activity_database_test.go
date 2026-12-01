package activity

import (
	"context"
	"testing"
	"time"

	"nihon-no-hikari-api/internal/testdb"
	"nihon-no-hikari-api/pkg/db"

	"github.com/google/uuid"
)

func TestActivityMigrationAndDatabase(t *testing.T) {
	pool := testdb.New(t, 20)
	ctx := context.Background()

	// Seed user and a historical submitted attempt before migration 21 to test backfill.
	userID, setID, _, _ := testdb.Fixture(t, pool)
	attemptID := uuid.New()
	// 2026-05-10 20:30:00 UTC = 2026-05-11 03:30:00 WIB -> rollover 04:00 -> local_day 2026-05-10
	submittedAt := time.Date(2026, 5, 10, 20, 30, 0, 0, time.UTC)
	if _, err := pool.Exec(ctx, `
		INSERT INTO attempts (id, user_id, question_set_id, attempt_number, status, submitted_at)
		VALUES ($1, $2, $3, 1, 'submitted', $4)
	`, attemptID, userID, setID, submittedAt); err != nil {
		t.Fatal(err)
	}

	testdb.Migrate(t, pool, 21, "up")

	// Verify historical backfill inserted with kind='backfill', xp=0, local_day='2026-05-10'
	var kind string
	var xp int16
	var localDay time.Time
	err := pool.QueryRow(ctx, `
		SELECT kind, xp, local_day
		FROM activity_events
		WHERE user_id = $1 AND idempotency_key = $2
	`, userID, "backfill:attempt:"+attemptID.String()).Scan(&kind, &xp, &localDay)
	if err != nil {
		t.Fatalf("backfill row missing: %v", err)
	}
	if kind != KindBackfill || xp != 0 || localDay.Format("2006-01-02") != "2026-05-10" {
		t.Fatalf("unexpected backfill row: kind=%s xp=%d localDay=%s", kind, xp, localDay.Format("2006-01-02"))
	}

	// Verify transactional Record idempotency and lazy freeze persistence.
	repo := NewRepository(pool)
	now := time.Date(2026, 5, 11, 10, 0, 0, 0, time.UTC)
	svc := &service{tx: db.NewTx(pool), repo: repo, clock: func() time.Time { return now }}

	ref := uuid.New()
	r1, err := svc.Record(ctx, RecordInput{
		UserID:          userID,
		Kind:            KindLessonComplete,
		RefID:           &ref,
		XP:              XPLessonComplete,
		DedupByLocalDay: true,
		OccurredAt:      now,
	})
	if err != nil || !r1.Recorded || r1.XPAwarded != 10 || r1.CurrentStreak != 1 {
		t.Fatalf("first Record failed: res=%+v err=%v", r1, err)
	}

	r2, err := svc.Record(ctx, RecordInput{
		UserID:          userID,
		Kind:            KindLessonComplete,
		RefID:           &ref,
		XP:              XPLessonComplete,
		DedupByLocalDay: true,
		OccurredAt:      now,
	})
	if err != nil || r2.Recorded || r2.XPAwarded != 0 || r2.TodayXP != 10 {
		t.Fatalf("duplicate Record failed: res=%+v err=%v", r2, err)
	}

	// Grant 1 freeze manually and jump 2 days ahead (1 missed day) -> lazy freeze should save streak.
	if _, err := pool.Exec(ctx, `UPDATE user_streaks SET freezes_available = 1 WHERE user_id = $1`, userID); err != nil {
		t.Fatal(err)
	}
	now = now.Add(48 * time.Hour)
	summary, err := svc.GetToday(ctx, userID)
	if err != nil {
		t.Fatalf("GetToday() error = %v", err)
	}
	if summary.CurrentStreak != 1 || summary.FreezesAvailable != 0 || !summary.StreakAtRisk {
		t.Fatalf("lazy freeze did not trigger properly: %+v", summary)
	}
	var freezeCount int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM streak_freeze_days WHERE user_id = $1 AND day = '2026-05-12'`, userID).Scan(&freezeCount); err != nil {
		t.Fatal(err)
	}
	if freezeCount != 1 {
		t.Fatalf("expected 1 freeze day row for 2026-05-12, got %d", freezeCount)
	}

	// Verify GetHeatmap returns backfill (2026-05-10), active event (2026-05-11), and frozen day (2026-05-12) sorted ASC.
	heatmap, err := svc.GetHeatmap(ctx, userID, 30)
	if err != nil {
		t.Fatalf("GetHeatmap() error = %v", err)
	}
	if heatmap.Days != 30 || heatmap.EndDate != "2026-05-13" || len(heatmap.Entries) != 3 {
		t.Fatalf("unexpected heatmap: %+v", heatmap)
	}
	if heatmap.Entries[0].Date != "2026-05-10" || !heatmap.Entries[0].HasBackfill || heatmap.Entries[0].XP != 0 {
		t.Fatalf("unexpected backfill heatmap entry: %+v", heatmap.Entries[0])
	}
	if heatmap.Entries[1].Date != "2026-05-11" || heatmap.Entries[1].XP != 10 || heatmap.Entries[1].EventCount != 1 {
		t.Fatalf("unexpected active heatmap entry: %+v", heatmap.Entries[1])
	}
	if heatmap.Entries[2].Date != "2026-05-12" || !heatmap.Entries[2].Frozen || heatmap.Entries[2].XP != 0 {
		t.Fatalf("unexpected frozen heatmap entry: %+v", heatmap.Entries[2])
	}

	// Verify down/up migration roundtrip cleanly.
	testdb.Migrate(t, pool, 21, "down")
	testdb.Migrate(t, pool, 21, "up")
}
