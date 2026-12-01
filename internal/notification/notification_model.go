package notification

import (
	"errors"
	"time"

	"github.com/google/uuid"
)

const (
	KindDailyReminder = "daily_reminder"

	StatusSent   = "sent"
	StatusFailed = "failed"

	ReasonDueCards     = "due_cards"
	ReasonStreakAtRisk = "streak_at_risk"
	ReasonDueAndStreak = "due_and_streak"

	WorkerInterval    = 15 * time.Minute
	MinDueForReminder = 10
	BatchLimit        = 100
	TokenTTL          = 90 * 24 * time.Hour

	advisoryLockKey = "gakkobit_email_reminder_worker"
)

var (
	ErrInvalidToken = errors.New("Tautan berhenti berlangganan tidak valid atau sudah kedaluwarsa.")
	ErrEmptySecret  = errors.New("kunci HMAC notifikasi belum dikonfigurasi")
)

type ReminderCandidate struct {
	UserID        uuid.UUID
	Email         string
	DisplayName   string
	LocalDay      time.Time
	DueCount      int
	CurrentStreak int
	StreakAtRisk  bool
}

func (c ReminderCandidate) Reason() string {
	hasDue := c.DueCount >= MinDueForReminder
	switch {
	case hasDue && c.StreakAtRisk:
		return ReasonDueAndStreak
	case c.StreakAtRisk:
		return ReasonStreakAtRisk
	default:
		return ReasonDueCards
	}
}

type LogRecord struct {
	ID           uuid.UUID
	UserID       uuid.UUID
	Kind         string
	LocalDay     time.Time
	Reason       string
	SentAt       time.Time
	Status       string
	ErrorMessage *string
}

type UnsubscribeRequest struct {
	Token string `json:"token" example:"eyJ..."`
}

type UnsubscribeResponse struct {
	Success bool   `json:"success" example:"true"`
	Message string `json:"message" example:"Pengingat email harian berhasil dinonaktifkan."`
}
