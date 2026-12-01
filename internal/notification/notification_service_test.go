package notification

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"nihon-no-hikari-api/pkg/mailer"

	"github.com/google/uuid"
)

type capturedMail struct {
	to      string
	subject string
	text    string
	html    string
	headers map[string]string
}

type mockMailer struct {
	sent []capturedMail
	err  error
}

func (m *mockMailer) Send(_ context.Context, to, subject, text, html string) error {
	return m.SendWithHeaders(context.Background(), to, subject, text, html, nil, nil)
}

func (m *mockMailer) SendWithAttachments(_ context.Context, to, subject, text, html string, _ []mailer.Attachment) error {
	return m.SendWithHeaders(context.Background(), to, subject, text, html, nil, nil)
}

func (m *mockMailer) SendWithHeaders(_ context.Context, to, subject, text, html string, _ []mailer.Attachment, headers map[string]string) error {
	if m.err != nil {
		return m.err
	}
	m.sent = append(m.sent, capturedMail{to: to, subject: subject, text: text, html: html, headers: headers})
	return nil
}

type mockNotifRepo struct {
	lockAcquired bool
	lockReleased bool
	candidates   []ReminderCandidate
	logs         []LogRecord
	disabledIDs  []uuid.UUID
}

func (m *mockNotifRepo) TryAcquireWorkerLock(context.Context) (func(context.Context), bool, error) {
	if !m.lockAcquired {
		return nil, false, nil
	}
	return func(context.Context) { m.lockReleased = true }, true, nil
}

func (m *mockNotifRepo) FindReminderCandidates(context.Context, time.Time, int) ([]ReminderCandidate, error) {
	return m.candidates, nil
}

func (m *mockNotifRepo) RecordLog(_ context.Context, record LogRecord) error {
	m.logs = append(m.logs, record)
	return nil
}

func (m *mockNotifRepo) DisableReminderByUserID(_ context.Context, userID uuid.UUID) error {
	m.disabledIDs = append(m.disabledIDs, userID)
	return nil
}

func TestProcessDueRemindersAndUnsubscribe(t *testing.T) {
	now := time.Date(2026, 5, 10, 12, 0, 0, 0, time.UTC)
	user1 := uuid.New()
	user2 := uuid.New()

	t.Run("skips cleanly when mailer is nil", func(t *testing.T) {
		repo := &mockNotifRepo{lockAcquired: true}
		svc := NewService(repo, nil, "https://app.gakkobit.test", "secret")
		sent, err := svc.ProcessDueReminders(context.Background(), now)
		if err != nil || sent != 0 || repo.lockReleased {
			t.Fatalf("expected clean no-op when mailer=nil, sent=%d err=%v", sent, err)
		}
	})

	t.Run("skips cleanly when advisory lock is held by another instance", func(t *testing.T) {
		repo := &mockNotifRepo{
			lockAcquired: false,
			candidates:   []ReminderCandidate{{UserID: user1, Email: "a@test.com", DueCount: 15}},
		}
		mail := &mockMailer{}
		svc := NewService(repo, mail, "https://app.gakkobit.test", "secret")
		sent, err := svc.ProcessDueReminders(context.Background(), now)
		if err != nil || sent != 0 || len(mail.sent) != 0 {
			t.Fatalf("expected skip when lock not acquired, sent=%d mails=%d err=%v", sent, len(mail.sent), err)
		}
	})

	t.Run("sends emails with RFC 8058 headers and records logs", func(t *testing.T) {
		repo := &mockNotifRepo{
			lockAcquired: true,
			candidates: []ReminderCandidate{
				{
					UserID:        user1,
					Email:         "kenji@test.com",
					DisplayName:   "Kenji",
					LocalDay:      time.Date(2026, 5, 10, 0, 0, 0, 0, time.UTC),
					DueCount:      15,
					CurrentStreak: 0,
					StreakAtRisk:  false,
				},
				{
					UserID:        user2,
					Email:         "yuki@test.com",
					DisplayName:   "Yuki",
					LocalDay:      time.Date(2026, 5, 10, 0, 0, 0, 0, time.UTC),
					DueCount:      3,
					CurrentStreak: 12,
					StreakAtRisk:  true,
				},
			},
		}
		mail := &mockMailer{}
		svc := &service{
			repo:       repo,
			mailer:     mail,
			appBaseURL: "https://app.gakkobit.test",
			hmacSecret: "secret-key",
			clock:      func() time.Time { return now },
		}

		sent, err := svc.ProcessDueReminders(context.Background(), now)
		if err != nil {
			t.Fatalf("ProcessDueReminders() error = %v", err)
		}
		if sent != 2 || !repo.lockReleased || len(mail.sent) != 2 || len(repo.logs) != 2 {
			t.Fatalf("sent=%d released=%v mails=%d logs=%d", sent, repo.lockReleased, len(mail.sent), len(repo.logs))
		}
		if !strings.Contains(mail.sent[0].subject, "15 kata") || !strings.Contains(mail.sent[0].html, "https://app.gakkobit.test/review") {
			t.Fatalf("unexpected due email: %+v", mail.sent[0])
		}
		if !strings.Contains(mail.sent[1].subject, "Streak 12 hari") {
			t.Fatalf("unexpected streak email: %+v", mail.sent[1])
		}
		if mail.sent[0].headers["List-Unsubscribe-Post"] != "List-Unsubscribe=One-Click" ||
			!strings.Contains(mail.sent[0].headers["List-Unsubscribe"], "https://app.gakkobit.test/api/v1/notifications/unsubscribe?token=") {
			t.Fatalf("missing or wrong RFC 8058 headers: %+v", mail.sent[0].headers)
		}
		if !strings.Contains(mail.sent[0].html, "https://app.gakkobit.test/notifications/unsubscribe?token=") ||
			!strings.Contains(mail.sent[0].text, "https://app.gakkobit.test/notifications/unsubscribe?token=") {
			t.Fatalf("missing human-clickable unsubscribe URL in body: %+v", mail.sent[0])
		}
		if repo.logs[0].Reason != ReasonDueCards || repo.logs[0].Status != StatusSent || repo.logs[1].Reason != ReasonStreakAtRisk {
			t.Fatalf("unexpected logs: %+v", repo.logs)
		}

		// Verify token embedded in email actually unsubscribes user1
		token, err := GenerateUnsubscribeToken("secret-key", user1, now)
		if err != nil {
			t.Fatal(err)
		}
		if err := svc.Unsubscribe(context.Background(), token); err != nil {
			t.Fatalf("Unsubscribe() error = %v", err)
		}
		if len(repo.disabledIDs) != 1 || repo.disabledIDs[0] != user1 {
			t.Fatalf("disabledIDs=%v; want [%v]", repo.disabledIDs, user1)
		}
	})

	t.Run("records failed status when mailer returns error", func(t *testing.T) {
		repo := &mockNotifRepo{
			lockAcquired: true,
			candidates: []ReminderCandidate{
				{UserID: user1, Email: "fail@test.com", LocalDay: time.Date(2026, 5, 10, 0, 0, 0, 0, time.UTC), DueCount: 10},
			},
		}
		mail := &mockMailer{err: errors.New("smtp connection refused")}
		svc := NewService(repo, mail, "https://app.gakkobit.test", "secret-key")
		sent, err := svc.ProcessDueReminders(context.Background(), now)
		if err != nil {
			t.Fatalf("ProcessDueReminders() error = %v", err)
		}
		if sent != 0 || len(repo.logs) != 1 || repo.logs[0].Status != StatusFailed || repo.logs[0].ErrorMessage == nil {
			t.Fatalf("expected failed log, sent=%d logs=%+v", sent, repo.logs)
		}
	})
}
