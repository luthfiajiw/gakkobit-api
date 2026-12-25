package league

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
	"nihon-no-hikari-api/internal/testdb"
	"nihon-no-hikari-api/pkg/db"
)

func TestWeeklyGroupsAndSettlement(t *testing.T) {
	pool := testdb.New(t, 39)
	ctx := context.Background()
	repo := NewRepository(pool)
	svc := NewService(db.NewTx(pool), repo)
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}

	ids := make([]uuid.UUID, 32)
	for i := range ids {
		ids[i] = uuid.New()
		exec("INSERT INTO users(id,email,display_name) VALUES($1,$2,$2)", ids[i], fmt.Sprintf("league%d@example.test", i))
		if i < 31 {
			if err := svc.setParticipation(ctx, ids[i], true); err != nil {
				t.Fatal(err)
			}
		}
		ref := uuid.New()
		// The valid event earns 150 XP. A duplicate on a different personal day and an unverified event earn nothing.
		for j, key := range []string{"first", "replay", "practice"} {
			kind := "quiz_attempt"
			if j == 2 {
				kind = "kanji_practice"
			}
			exec(`INSERT INTO activity_events(user_id,kind,ref_id,xp,local_day,idempotency_key)
                VALUES($1,$2,$3,150,CURRENT_DATE+$4::int,$5)`, ids[i], kind, ref, j, key)
		}
	}
	if err := svc.withLock(ctx, func(txCtx context.Context) error { return repo.process(txCtx) }); err != nil {
		t.Fatal(err)
	}
	primary, err := repo.board(ctx, ids[0])
	if err != nil || len(primary.Entries) != 30 || primary.Entries[0].XP != 150 || !primary.Entries[0].IsCurrentUser {
		t.Fatalf("unexpected primary group: %+v %v", primary, err)
	}
	overflow, err := repo.board(ctx, ids[30])
	if err != nil || len(overflow.Entries) != 1 {
		t.Fatalf("unexpected overflow group: %+v %v", overflow, err)
	}
	private, err := repo.board(ctx, ids[31])
	if err != nil || len(private.Entries) != 0 || private.Enabled {
		t.Fatalf("unexpected private board: %+v %v", private, err)
	}
	if err := svc.setParticipation(ctx, ids[1], false); err != nil {
		t.Fatal(err)
	}
	if err := svc.setParticipation(ctx, ids[1], true); err != nil {
		t.Fatal(err)
	}
	board, err := repo.board(ctx, ids[1])
	if err != nil || len(board.Entries) != 0 {
		t.Fatalf("withdrawn learner rejoined: %+v %v", board, err)
	}
	for range 2 {
		exec("SELECT settle_league_week($1)", primary.StartsAt)
	}
	history, err := repo.history(ctx, ids[0])
	if err != nil || len(history) != 1 || history[0].NextTier != "Silver" || history[0].Size != 29 {
		t.Fatalf("settlement was not stable: %+v %v", history, err)
	}
}

func TestWeeklyRollover(t *testing.T) {
	pool := testdb.New(t, 39)
	ending := time.Date(2026, 12, 20, 21, 0, 0, 0, time.UTC)
	for _, pair := range [][2]time.Time{{ending.Add(-time.Second), ending.AddDate(0, 0, -7)}, {ending, ending}} {
		var result time.Time
		if err := pool.QueryRow(context.Background(), "SELECT league_week($1)", pair[0]).Scan(&result); err != nil || !result.Equal(pair[1]) {
			t.Fatalf("start for %v: got %v, want %v (%v)", pair[0], result, pair[1], err)
		}
	}
}
