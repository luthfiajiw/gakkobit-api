package ai

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
)

type providerFunc func(context.Context, Prompt) (json.RawMessage, Usage, error)

func (p providerFunc) Generate(ctx context.Context, prompt Prompt) (json.RawMessage, Usage, error) {
	return p(ctx, prompt)
}

type ledgerStub struct {
	reservations []Entry
	statuses     []string
	costs        []int64
	maxCalls     int
}

func (l *ledgerStub) Reserve(_ context.Context, e Entry, _, _ int, _ int64) (int64, error) {
	if len(l.reservations) >= l.maxCalls {
		return 0, ErrRateLimit
	}
	l.reservations = append(l.reservations, e)
	return int64(len(l.reservations)), nil
}

func (l *ledgerStub) Finish(_ context.Context, _ int64, _ Usage, cost int64, _, _ int, _ int64, status, _ string) error {
	l.statuses = append(l.statuses, status)
	l.costs = append(l.costs, cost)
	return nil
}

func TestGenerateChargesEachAttemptAndKeepsPartialResult(t *testing.T) {
	type result struct {
		Items []string `json:"items"`
	}
	ledger := &ledgerStub{maxCalls: 2}
	calls := 0
	engine := &Engine{
		Log: ledger, Timeout: time.Second, Retries: 1, Budget: 1, InputPrice: 1, OutputPrice: 2,
		Provider: providerFunc(func(_ context.Context, p Prompt) (json.RawMessage, Usage, error) {
			calls++
			if calls == 1 {
				return json.RawMessage(`{"unexpected":true}`), Usage{InputTokens: 10, OutputTokens: 10}, nil
			}
			return json.RawMessage(`{"items":["valid"]}`), Usage{InputTokens: 10, OutputTokens: 10}, nil
		}),
	}
	run := func() (result, Meta, error) {
		return Generate(context.Background(), engine, uuid.New(), "test", "generate", struct{}{},
			Prompt{Name: "test_v1", MaxOutputTokens: 100}, 2, func(r *result) (int, int) {
				return len(r.Items), len(r.Items)
			})
	}
	got, meta, err := run()
	if err != nil || len(got.Items) != 1 || meta != (Meta{2, 1, 1}) {
		t.Fatalf("result = %#v, meta = %#v, err = %v", got, meta, err)
	}
	if calls != 2 || len(ledger.statuses) != 2 || ledger.statuses[0] != "failed" || ledger.statuses[1] != "partial" ||
		ledger.costs[0] != 30 || ledger.reservations[0].Reserved <= 30 {
		t.Fatalf("incorrect attempt accounting: calls=%d ledger=%#v", calls, ledger)
	}
	if _, _, err := run(); !errors.Is(err, ErrRateLimit) || calls != 2 {
		t.Fatalf("quota must block provider call: calls=%d, err=%v", calls, err)
	}
}
