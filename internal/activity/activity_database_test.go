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

func TestLessonXPOnceMigrationAndDatabase(t *testing.T) {
	pool := testdb.New(t, 22)
	ctx := context.Background()

	userID, _, _, _ := testdb.Fixture(t, pool)

	var moduleID, lessonA uuid.UUID
	if err := pool.QueryRow(ctx, `SELECT module_id, id FROM lessons LIMIT 1`).Scan(&moduleID, &lessonA); err != nil {
		t.Fatal(err)
	}
	lessonB := uuid.New()
	lessonC := uuid.New()
	for idx, l := range []struct {
		id   uuid.UUID
		slug string
	}{
		{id: lessonB, slug: "lesson-b"},
		{id: lessonC, slug: "lesson-c"},
	} {
		if _, err := pool.Exec(ctx, `
			INSERT INTO lessons (id, module_id, slug, title, order_index, is_entry, is_published, content)
			VALUES ($1, $2, $3, $3, $4, false, true, '{}')
		`, l.id, moduleID, l.slug, idx+1); err != nil {
			t.Fatal(err)
		}
	}

	// 1. Lesson A completed before 04:00 WIB (2026-05-10 20:30 UTC = 2026-05-11 03:30 WIB -> 2026-05-10) without activity_events.
	completedA := time.Date(2026, 5, 10, 20, 30, 0, 0, time.UTC)
	if _, err := pool.Exec(ctx, `
		INSERT INTO user_lesson_progress (user_id, lesson_id, status, completed_at, updated_at)
		VALUES ($1, $2, 'completed', $3, $3)
	`, userID, lessonA, completedA); err != nil {
		t.Fatal(err)
	}

	// 2. Lesson B completed with legacy daily-key activity_event (10 XP).
	completedB := time.Date(2026, 5, 10, 12, 0, 0, 0, time.UTC)
	if _, err := pool.Exec(ctx, `
		INSERT INTO user_lesson_progress (user_id, lesson_id, status, completed_at, updated_at)
		VALUES ($1, $2, 'completed', $3, $3)
	`, userID, lessonB, completedB); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO activity_events (id, user_id, kind, ref_id, xp, local_day, idempotency_key, created_at)
		VALUES ($1, $2, 'lesson_complete', $3, 10, '2026-05-10', $4, $5)
	`, uuid.New(), userID, lessonB, "lesson_complete:"+lessonB.String()+":2026-05-10", completedB); err != nil {
		t.Fatal(err)
	}

	// 3. Lesson C still in_progress.
	if _, err := pool.Exec(ctx, `
		INSERT INTO user_lesson_progress (user_id, lesson_id, status, updated_at)
		VALUES ($1, $2, 'in_progress', now())
	`, userID, lessonC); err != nil {
		t.Fatal(err)
	}

	testdb.Migrate(t, pool, 23, "up")

	// Verify Lesson A backfilled with 0 XP and rollover local_day 2026-05-10.
	var xpA int16
	var dayA time.Time
	if err := pool.QueryRow(ctx, `
		SELECT xp, local_day
		FROM activity_events
		WHERE user_id = $1 AND kind = 'lesson_complete' AND idempotency_key = $2
	`, userID, "lesson_complete:"+lessonA.String()).Scan(&xpA, &dayA); err != nil {
		t.Fatalf("expected backfill row for lesson A: %v", err)
	}
	if xpA != 0 || dayA.Format("2006-01-02") != "2026-05-10" {
		t.Fatalf("unexpected lesson A backfill: xp=%d day=%s", xpA, dayA.Format("2006-01-02"))
	}

	// Verify Lesson B did NOT receive a duplicate 0-XP row.
	var countB int
	if err := pool.QueryRow(ctx, `
		SELECT COUNT(*)
		FROM activity_events
		WHERE user_id = $1 AND kind = 'lesson_complete' AND ref_id = $2
	`, userID, lessonB).Scan(&countB); err != nil {
		t.Fatal(err)
	}
	if countB != 1 {
		t.Fatalf("expected 1 event for lesson B, got %d", countB)
	}

	now := time.Date(2026, 5, 11, 10, 0, 0, 0, time.UTC)
	svc := &service{tx: db.NewTx(pool), repo: NewRepository(pool), clock: func() time.Time { return now }}

	// Recording Lesson A with OncePerRef must return 0 XP.
	resA, err := svc.Record(ctx, RecordInput{
		UserID:     userID,
		Kind:       KindLessonComplete,
		RefID:      &lessonA,
		XP:         XPLessonComplete,
		OncePerRef: true,
		OccurredAt: now,
	})
	if err != nil || resA.Recorded || resA.XPAwarded != 0 {
		t.Fatalf("lesson A Record should not award XP: res=%+v err=%v", resA, err)
	}

	// Recording Lesson B on next day with OncePerRef must return 0 XP.
	resB, err := svc.Record(ctx, RecordInput{
		UserID:     userID,
		Kind:       KindLessonComplete,
		RefID:      &lessonB,
		XP:         XPLessonComplete,
		OncePerRef: true,
		OccurredAt: now,
	})
	if err != nil || resB.Recorded || resB.XPAwarded != 0 {
		t.Fatalf("lesson B Record should not award XP: res=%+v err=%v", resB, err)
	}

	// Completing Lesson C awards +10 XP once, then 0 XP on next day.
	resC1, err := svc.Record(ctx, RecordInput{
		UserID:     userID,
		Kind:       KindLessonComplete,
		RefID:      &lessonC,
		XP:         XPLessonComplete,
		OncePerRef: true,
		OccurredAt: now,
	})
	if err != nil || !resC1.Recorded || resC1.XPAwarded != 10 {
		t.Fatalf("lesson C first Record failed: res=%+v err=%v", resC1, err)
	}
	resC2, err := svc.Record(ctx, RecordInput{
		UserID:     userID,
		Kind:       KindLessonComplete,
		RefID:      &lessonC,
		XP:         XPLessonComplete,
		OncePerRef: true,
		OccurredAt: now.Add(24 * time.Hour),
	})
	if err != nil || resC2.Recorded || resC2.XPAwarded != 0 {
		t.Fatalf("lesson C repeat Record should not award XP: res=%+v err=%v", resC2, err)
	}

	// Down migration removes only 0-XP migration rows, preserving real 10-XP rows on B and C.
	testdb.Migrate(t, pool, 23, "down")
	var countA, countBAfter, countCAfter int
	_ = pool.QueryRow(ctx, `SELECT COUNT(*) FROM activity_events WHERE user_id=$1 AND kind='lesson_complete' AND ref_id=$2`, userID, lessonA).Scan(&countA)
	_ = pool.QueryRow(ctx, `SELECT COUNT(*) FROM activity_events WHERE user_id=$1 AND kind='lesson_complete' AND ref_id=$2`, userID, lessonB).Scan(&countBAfter)
	_ = pool.QueryRow(ctx, `SELECT COUNT(*) FROM activity_events WHERE user_id=$1 AND kind='lesson_complete' AND ref_id=$2`, userID, lessonC).Scan(&countCAfter)
	if countA != 0 || countBAfter != 1 || countCAfter != 1 {
		t.Fatalf("unexpected event counts after down migration: A=%d B=%d C=%d", countA, countBAfter, countCAfter)
	}

	testdb.Migrate(t, pool, 23, "up")
}

func TestPracticeCompleteMigration25AndDatabase(t *testing.T) {
	pool := testdb.New(t, 25)
	ctx := context.Background()

	userID, _, _, _ := testdb.Fixture(t, pool)
	itemID := uuid.New()

	// 2026-05-10 10:00 UTC = 2026-05-10 17:00 WIB -> local_day 2026-05-10
	now := time.Date(2026, 5, 10, 10, 0, 0, 0, time.UTC)
	svc := &service{tx: db.NewTx(pool), repo: NewRepository(pool), clock: func() time.Time { return now }}

	// 1. First completion awards 2 XP and starts streak
	res1, err := svc.CompletePractice(ctx, userID, PracticeCompleteRequest{
		Kind:   KindKanjiPractice,
		ItemID: itemID,
	})
	if err != nil || !res1.Recorded || res1.XPAwarded != 2 || res1.TodayXP != 2 || res1.CurrentStreak != 1 {
		t.Fatalf("first CompletePractice failed: res=%+v err=%v", res1, err)
	}

	// Verify stored idempotency_key format <kind>:<item_id>:<local_day>
	var storedKey string
	var storedXP int16
	if err := pool.QueryRow(ctx, `
		SELECT idempotency_key, xp
		FROM activity_events
		WHERE user_id = $1 AND kind = $2 AND ref_id = $3
	`, userID, KindKanjiPractice, itemID).Scan(&storedKey, &storedXP); err != nil {
		t.Fatalf("expected practice event row: %v", err)
	}
	if storedKey != "kanji_practice:"+itemID.String()+":2026-05-10" || storedXP != 2 {
		t.Fatalf("unexpected stored event: key=%q xp=%d", storedKey, storedXP)
	}

	// 2. Repeat before 04:00 WIB rollover (03:30 WIB on May 11 -> still May 10) -> idempotent 0 XP
	now = time.Date(2026, 5, 10, 20, 30, 0, 0, time.UTC)
	resDup, err := svc.CompletePractice(ctx, userID, PracticeCompleteRequest{
		Kind:   KindKanjiPractice,
		ItemID: itemID,
	})
	if err != nil || resDup.Recorded || resDup.XPAwarded != 0 || resDup.TodayXP != 2 || resDup.CurrentStreak != 1 {
		t.Fatalf("duplicate pre-rollover CompletePractice failed: res=%+v err=%v", resDup, err)
	}

	// 3. After 04:00 WIB rollover (04:00 WIB on May 11 -> May 11) -> awards 2 XP and increments streak to 2
	now = time.Date(2026, 5, 10, 21, 0, 0, 0, time.UTC)
	resNextDay, err := svc.CompletePractice(ctx, userID, PracticeCompleteRequest{
		Kind:   KindKanjiPractice,
		ItemID: itemID,
	})
	if err != nil || !resNextDay.Recorded || resNextDay.XPAwarded != 2 || resNextDay.TodayXP != 2 || resNextDay.CurrentStreak != 2 {
		t.Fatalf("next-day CompletePractice failed: res=%+v err=%v", resNextDay, err)
	}

	// 4. Verify all other new kinds pass the DB CHECK constraint
	for _, kind := range []string{KindGrammarPractice, KindReadingComplete, KindListeningAttempt, KindSpeakingPractice} {
		ref := uuid.New()
		r, err := svc.Record(ctx, RecordInput{
			UserID:          userID,
			Kind:            kind,
			RefID:           &ref,
			XP:              XPPracticeComplete,
			DedupByLocalDay: true,
			OccurredAt:      now,
		})
		if err != nil || !r.Recorded || r.XPAwarded != 2 {
			t.Fatalf("Record(%s) failed: res=%+v err=%v", kind, r, err)
		}
	}

	// 5. Verify migration 25 down/up roundtrip succeeds cleanly even with new practice kinds present
	testdb.Migrate(t, pool, 25, "down")
	testdb.Migrate(t, pool, 25, "up")
}
