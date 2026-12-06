package notification

import (
	"context"
	"testing"
	"time"

	"nihon-no-hikari-api/internal/testdb"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

func execSQL(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) {
	t.Helper()
	if _, err := pool.Exec(context.Background(), sql, args...); err != nil {
		t.Fatal(err)
	}
}

func TestNotificationDatabaseEligibilityDedupAndAdvisoryLock(t *testing.T) {
	pool := testdb.New(t, 27)
	ctx := context.Background()

	// Reference time: 2026-05-10 12:30 UTC = 2026-05-10 19:30 WIB (within [19, 21) window for Asia/Jakarta)
	now := time.Date(2026, 5, 10, 12, 30, 0, 0, time.UTC)

	userDue := uuid.New()
	userStreak := uuid.New()
	userActiveToday := uuid.New()
	userDisabled := uuid.New()
	userWrongHour := uuid.New()

	execSQL(t, pool, `INSERT INTO users(id, email, display_name, role, timezone, email_reminder_enabled, email_reminder_hour) VALUES
		($1, 'due@test.com', 'Due User', 'User', 'Asia/Jakarta', true, 19),
		($2, 'streak@test.com', 'Streak User', 'User', 'Asia/Jakarta', true, 19),
		($3, 'active@test.com', 'Active User', 'User', 'Asia/Jakarta', true, 19),
		($4, 'disabled@test.com', 'Disabled User', 'User', 'Asia/Jakarta', false, 19),
		($5, 'wronghour@test.com', 'Wrong Hour', 'User', 'Asia/Jakarta', true, 10)`,
		userDue, userStreak, userActiveToday, userDisabled, userWrongHour)

	// Seed 10 due cards for userDue on an active+visible topic
	coverID := uuid.New()
	topicID := uuid.New()
	execSQL(t, pool, `INSERT INTO kotoba_media(id, kind, bucket, object_path, mime_type, size_bytes, uploaded_by, status)
		VALUES($1, 'cover', 'covers', 'notif.png', 'image/png', 100, $2, 'ready')`, coverID, userDue)
	execSQL(t, pool, `INSERT INTO kotoba_topics(id, level_id, title, category, description, order_index, is_active, is_visible, cover_media_id)
		VALUES($1, (SELECT id FROM levels WHERE code='N5'), 'Notif Topic', 'Dasar', 'Desc', 1, true, true, $2)`, topicID, coverID)
	for i := 1; i <= 10; i++ {
		vocabID := uuid.New()
		execSQL(t, pool, `INSERT INTO kotoba_vocabularies(id, topic_id, kanji, hiragana, furigana, romaji, translation, example_japanese, example_indonesian, type, order_index)
			VALUES($1, $2, '語', 'ご', '[]', 'go', 'kata', '語。', 'Kata.', 'noun', $3)`, vocabID, topicID, i)
		execSQL(t, pool, `INSERT INTO srs_cards(user_id, item_type, item_id, source_type, source_id, state, stability, difficulty, due_at, introduced_at)
			VALUES($1, 'vocabulary', $2, 'kotoba_topic', $3, 2, 5.0, 5.0, $4, $5)`, userDue, vocabID, topicID, now.Add(-time.Hour), now.Add(-48*time.Hour))
	}

	// Seed streak_at_risk (anchored yesterday 2026-05-09) for userStreak, userActiveToday, userDisabled, userWrongHour
	for _, uid := range []uuid.UUID{userStreak, userActiveToday, userDisabled, userWrongHour} {
		execSQL(t, pool, `INSERT INTO user_streaks(user_id, current_streak, longest_streak, last_active_day, streak_anchored_day)
			VALUES($1, 5, 5, '2026-05-09', '2026-05-09')`, uid)
	}
	// userActiveToday already recorded non-backfill activity today -> must NOT receive reminder
	execSQL(t, pool, `INSERT INTO activity_events(id, user_id, kind, xp, local_day, idempotency_key)
		VALUES($1, $2, 'lesson_complete', 10, '2026-05-10', 'active-today')`, uuid.New(), userActiveToday)

	repo := NewRepository(pool)
	mail := &mockMailer{}
	svc := NewService(repo, mail, "https://app.gakkobit.test", "db-secret")

	// 1. Advisory lock exclusion check: acquiring manually blocks ProcessDueReminders
	release, acquired, err := repo.TryAcquireWorkerLock(ctx)
	if err != nil || !acquired {
		t.Fatalf("expected manual advisory lock acquire, acquired=%v err=%v", acquired, err)
	}
	blockedSent, err := svc.ProcessDueReminders(ctx, now)
	if err != nil || blockedSent != 0 {
		t.Fatalf("expected 0 sent while lock held, got sent=%d err=%v", blockedSent, err)
	}
	release(ctx)

	// 2. First worker pass sends exactly 2 reminders (userDue + userStreak)
	sent1, err := svc.ProcessDueReminders(ctx, now)
	if err != nil {
		t.Fatalf("first ProcessDueReminders() error = %v", err)
	}
	if sent1 != 2 || len(mail.sent) != 2 {
		t.Fatalf("expected 2 emails sent, got sent=%d mails=%d", sent1, len(mail.sent))
	}

	// 3. Second pass on same local_day sends 0 (dedup via notification_logs)
	sent2, err := svc.ProcessDueReminders(ctx, now.Add(15*time.Minute))
	if err != nil || sent2 != 0 {
		t.Fatalf("expected 0 on second pass same day, got sent=%d err=%v", sent2, err)
	}

	// 4. Unsubscribe disables email_reminder_enabled for userDue
	token, err := GenerateUnsubscribeToken("db-secret", userDue, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.Unsubscribe(ctx, token); err != nil {
		t.Fatalf("Unsubscribe() error = %v", err)
	}
	var enabled bool
	if err := pool.QueryRow(ctx, `SELECT email_reminder_enabled FROM users WHERE id = $1`, userDue).Scan(&enabled); err != nil {
		t.Fatal(err)
	}
	if enabled {
		t.Fatal("expected email_reminder_enabled=false after unsubscribe")
	}

	// 5. Migration 22 down/up roundtrip
	testdb.Migrate(t, pool, 22, "down")
	testdb.Migrate(t, pool, 22, "up")
}
