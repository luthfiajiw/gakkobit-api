package srs

import (
	"testing"
	"time"
)

func TestSchedulerNewCardTransitionsAndPreviews(t *testing.T) {
	s := NewScheduler()
	now := time.Date(2026, 5, 10, 10, 0, 0, 0, time.UTC)
	card := CardState{State: StateNew, DueAt: now}

	previews := s.PreviewIntervals(card, now)
	if previews.Again.Seconds != 60 || previews.Again.Label != "1 mnt" {
		t.Fatalf("unexpected Again preview: %+v", previews.Again)
	}
	if previews.Hard.Seconds != 300 || previews.Hard.Label != "5 mnt" {
		t.Fatalf("unexpected Hard preview: %+v", previews.Hard)
	}
	if previews.Good.Seconds != 600 || previews.Good.Label != "10 mnt" {
		t.Fatalf("unexpected Good preview: %+v", previews.Good)
	}
	if previews.Easy.Seconds < 86400 {
		t.Fatalf("expected Easy preview >= 1 day, got %+v", previews.Easy)
	}

	// Again on New card -> Learning, 1m later
	againCard, err := s.Review(card, RatingAgain, now)
	if err != nil {
		t.Fatalf("Review(Again) error = %v", err)
	}
	if againCard.State != StateLearning || againCard.Reps != 1 || againCard.DueAt.Sub(now) != time.Minute {
		t.Fatalf("unexpected Again card: %+v", againCard)
	}

	// Good on Learning card -> graduates to Review with >= 1 day interval
	graduated, err := s.Review(againCard, RatingGood, now.Add(time.Minute))
	if err != nil {
		t.Fatalf("Review(Good on Learning) error = %v", err)
	}
	if graduated.State != StateReview || graduated.ScheduledDays < 1 || graduated.Stability <= 0 {
		t.Fatalf("unexpected graduated card: %+v", graduated)
	}

	// Again on Review card -> Relearning, Lapses increments
	lapsed, err := s.Review(graduated, RatingAgain, graduated.DueAt)
	if err != nil {
		t.Fatalf("Review(Again on Review) error = %v", err)
	}
	if lapsed.State != StateRelearning || lapsed.Lapses != 1 {
		t.Fatalf("unexpected lapsed card: %+v", lapsed)
	}

	// Invalid rating rejected
	if _, err := s.Review(card, 0, now); err == nil {
		t.Fatal("expected error for rating 0")
	}
	if _, err := s.Review(card, 5, now); err == nil {
		t.Fatal("expected error for rating 5")
	}
}

func TestFormatInterval(t *testing.T) {
	tests := []struct {
		d    time.Duration
		want string
	}{
		{0, "< 1 mnt"},
		{30 * time.Second, "< 1 mnt"},
		{time.Minute, "1 mnt"},
		{10 * time.Minute, "10 mnt"},
		{2 * time.Hour, "2 jam"},
		{24 * time.Hour, "1 hari"},
		{4 * 24 * time.Hour, "4 hari"},
		{60 * 24 * time.Hour, "2 bln"},
		{400 * 24 * time.Hour, "1 thn"},
	}
	for _, tt := range tests {
		if got := FormatInterval(tt.d); got != tt.want {
			t.Errorf("FormatInterval(%v) = %q, want %q", tt.d, got, tt.want)
		}
	}
}
