package srs

import (
	"fmt"
	"math"
	"time"

	fsrs "github.com/open-spaced-repetition/go-fsrs"
)

type Scheduler interface {
	Review(card CardState, rating int16, now time.Time) (CardState, error)
	PreviewIntervals(card CardState, now time.Time) PreviewIntervals
}

type fsrsScheduler struct {
	params fsrs.Parameters
}

func NewScheduler() Scheduler {
	params := fsrs.DefaultParam()
	params.RequestRetention = DesiredRetention
	return &fsrsScheduler{params: params}
}

func toFSRSCard(card CardState, now time.Time) (fsrs.Card, time.Time) {
	evalNow := now.UTC()
	if card.State == StateNew && card.Reps == 0 {
		c := fsrs.NewCard()
		if !card.DueAt.IsZero() {
			c.Due = card.DueAt.UTC()
		} else {
			c.Due = evalNow
		}
		return c, evalNow
	}

	c := fsrs.Card{
		Due:           card.DueAt.UTC(),
		Stability:     card.Stability,
		Difficulty:    card.Difficulty,
		ElapsedDays:   uint64(max(card.ElapsedDays, 0)),
		ScheduledDays: uint64(max(card.ScheduledDays, 0)),
		Reps:          uint64(max(card.Reps, 0)),
		Lapses:        uint64(max(card.Lapses, 0)),
		State:         fsrs.State(card.State),
	}
	if card.LastReviewAt != nil {
		last := card.LastReviewAt.UTC()
		c.LastReview = last
		if evalNow.Before(last) {
			evalNow = last
		}
	}
	return c, evalNow
}

func fromFSRSCard(c fsrs.Card) CardState {
	last := c.LastReview.UTC()
	return CardState{
		State:         int16(c.State),
		Stability:     c.Stability,
		Difficulty:    c.Difficulty,
		ElapsedDays:   int(c.ElapsedDays),
		ScheduledDays: int(c.ScheduledDays),
		Reps:          int(c.Reps),
		Lapses:        int(c.Lapses),
		DueAt:         c.Due.UTC(),
		LastReviewAt:  &last,
	}
}

func (s *fsrsScheduler) Review(card CardState, rating int16, now time.Time) (CardState, error) {
	if rating < RatingAgain || rating > RatingEasy {
		return CardState{}, ErrInvalidRating
	}
	fCard, evalNow := toFSRSCard(card, now)
	scheduling := s.params.Repeat(fCard, evalNow)
	info, ok := scheduling[fsrs.Rating(rating)]
	if !ok {
		return CardState{}, ErrInvalidRating
	}
	return fromFSRSCard(info.Card), nil
}

func (s *fsrsScheduler) PreviewIntervals(card CardState, now time.Time) PreviewIntervals {
	fCard, evalNow := toFSRSCard(card, now)
	scheduling := s.params.Repeat(fCard, evalNow)

	makePreview := func(r fsrs.Rating) IntervalPreview {
		d := scheduling[r].Card.Due.Sub(evalNow)
		if d < 0 {
			d = 0
		}
		return IntervalPreview{
			Label:   FormatInterval(d),
			Seconds: int64(math.Round(d.Seconds())),
		}
	}

	return PreviewIntervals{
		Again: makePreview(fsrs.Again),
		Hard:  makePreview(fsrs.Hard),
		Good:  makePreview(fsrs.Good),
		Easy:  makePreview(fsrs.Easy),
	}
}

// FormatInterval formats a scheduling interval into a concise Indonesian label.
func FormatInterval(d time.Duration) string {
	if d < time.Minute {
		return "< 1 mnt"
	}
	if d < time.Hour {
		mins := int(math.Round(d.Minutes()))
		if mins >= 60 {
			return "1 jam"
		}
		return fmt.Sprintf("%d mnt", max(mins, 1))
	}
	if d < 24*time.Hour {
		hours := int(math.Round(d.Hours()))
		if hours >= 24 {
			return "1 hari"
		}
		return fmt.Sprintf("%d jam", max(hours, 1))
	}
	days := int(math.Round(d.Hours() / 24.0))
	if days < 30 {
		return fmt.Sprintf("%d hari", max(days, 1))
	}
	if days < 365 {
		months := int(math.Round(float64(days) / 30.0))
		if months >= 12 {
			return "1 thn"
		}
		return fmt.Sprintf("%d bln", max(months, 1))
	}
	years := int(math.Round(float64(days) / 365.0))
	return fmt.Sprintf("%d thn", max(years, 1))
}
