package ai_test

import (
	"context"
	"errors"
	"testing"

	"nihon-no-hikari-api/internal/testdb"
	"nihon-no-hikari-api/pkg/ai"

	"github.com/google/uuid"
)

func TestPostgresLedgerReservesSharedBudget(t *testing.T) {
	ctx := context.Background()
	ledger := ai.PostgresLedger{Pool: testdb.New(t, 42)}
	entry := ai.Entry{User: uuid.New(), Feature: "reading", Operation: "full", Model: "test", PromptVersion: "v1", Reserved: 60, Requested: 1}
	first, err := ledger.Reserve(ctx, entry, 1, 10, 100)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ledger.Reserve(ctx, entry, 1, 10, 1000); !errors.Is(err, ai.ErrRateLimit) {
		t.Fatalf("minute quota: got %v", err)
	}
	entry.User = uuid.New()
	if _, err := ledger.Reserve(ctx, entry, 1, 10, 100); !errors.Is(err, ai.ErrRateLimit) {
		t.Fatalf("budget must be shared: got %v", err)
	}
	if err := ledger.Finish(ctx, first, ai.Usage{InputTokens: 10, OutputTokens: 10}, 20, 1, 1, 10, "success", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := ledger.Reserve(ctx, entry, 1, 10, 100); err != nil {
		t.Fatalf("settling unused cost should release capacity: %v", err)
	}
}
