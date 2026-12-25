package notification

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"nihon-no-hikari-api/pkg/mailer"

	"github.com/google/uuid"
)

type Service interface {
	ProcessDueReminders(ctx context.Context, now time.Time) (int, error)
	Unsubscribe(ctx context.Context, token string) error
	RunWorker(ctx context.Context)
}

type service struct {
	repo       Repository
	mailer     mailer.Mailer
	appBaseURL string
	hmacSecret string
	clock      func() time.Time
}

func NewService(repo Repository, mail mailer.Mailer, appBaseURL, hmacSecret string) Service {
	return &service{
		repo:       repo,
		mailer:     mail,
		appBaseURL: strings.TrimRight(strings.TrimSpace(appBaseURL), "/"),
		hmacSecret: strings.TrimSpace(hmacSecret),
		clock:      time.Now,
	}
}

func (s *service) now() time.Time {
	if s.clock != nil {
		return s.clock().UTC()
	}
	return time.Now().UTC()
}

func (s *service) ProcessDueReminders(ctx context.Context, now time.Time) (int, error) {
	if s.mailer == nil {
		return 0, nil
	}
	if s.hmacSecret == "" {
		return 0, ErrEmptySecret
	}

	release, acquired, err := s.repo.TryAcquireWorkerLock(ctx)
	if err != nil {
		return 0, err
	}
	if !acquired {
		return 0, nil
	}
	defer func() {
		unlockCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		release(unlockCtx)
	}()

	candidates, err := s.repo.FindReminderCandidates(ctx, now.UTC(), BatchLimit)
	if err != nil {
		return 0, err
	}

	sentCount := 0
	for _, candidate := range candidates {
		if err := ctx.Err(); err != nil {
			return sentCount, err
		}

		token, err := GenerateUnsubscribeToken(s.hmacSecret, candidate.UserID, now.UTC())
		if err != nil {
			return sentCount, err
		}

		rendered := RenderDailyReminderEmail(s.appBaseURL, candidate, token)

		var sendErr error
		if hm, ok := s.mailer.(mailer.HeaderMailer); ok {
			headers := map[string]string{
				"List-Unsubscribe":      fmt.Sprintf("<%s>", rendered.OneClickUnsubscribeURL),
				"List-Unsubscribe-Post": "List-Unsubscribe=One-Click",
			}
			sendErr = hm.SendWithHeaders(ctx, candidate.Email, rendered.Subject, rendered.TextBody, rendered.HTMLBody, nil, headers)
		} else {
			sendErr = s.mailer.Send(ctx, candidate.Email, rendered.Subject, rendered.TextBody, rendered.HTMLBody)
		}

		logRecord := LogRecord{
			ID:       uuid.New(),
			UserID:   candidate.UserID,
			Kind:     KindDailyReminder,
			LocalDay: candidate.LocalDay,
			Reason:   candidate.Reason(),
			SentAt:   now.UTC(),
			Status:   StatusSent,
		}
		if sendErr != nil {
			errMsg := sendErr.Error()
			logRecord.Status = StatusFailed
			logRecord.ErrorMessage = &errMsg
			slog.Error("failed to send daily reminder email", "user_id", candidate.UserID, "error", sendErr)
		} else {
			sentCount++
		}

		if logErr := s.repo.RecordLog(ctx, logRecord); logErr != nil {
			slog.Error("failed to record notification log", "user_id", candidate.UserID, "error", logErr)
		}
	}

	return sentCount, nil
}

func (s *service) Unsubscribe(ctx context.Context, token string) error {
	userID, err := VerifyUnsubscribeToken(s.hmacSecret, token, s.now())
	if err != nil {
		return ErrInvalidToken
	}
	return s.repo.DisableReminderByUserID(ctx, userID)
}
