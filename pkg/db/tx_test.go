package db_test

import (
	"context"
	"errors"
	"testing"

	"nihon-no-hikari-api/pkg/db"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

type fakeTx struct {
	pgx.Tx
	committed        bool
	rolledBack       bool
	rollbackCtxErr   error
	rollbackHasDeadl bool
	nestedBegins     int
	commitErr        error
	rollbackErr      error
}

func (f *fakeTx) Commit(context.Context) error {
	f.committed = true
	return f.commitErr
}

func (f *fakeTx) Rollback(ctx context.Context) error {
	f.rolledBack = true
	f.rollbackCtxErr = ctx.Err()
	_, f.rollbackHasDeadl = ctx.Deadline()
	return f.rollbackErr
}

func (f *fakeTx) Begin(context.Context) (pgx.Tx, error) {
	f.nestedBegins++
	return &fakeTx{}, nil
}

type fakeStarter struct {
	begins int
	tx     *fakeTx
	err    error
}

func (s *fakeStarter) Begin(context.Context) (pgx.Tx, error) {
	s.begins++
	if s.err != nil {
		return nil, s.err
	}
	if s.tx != nil && s.begins == 1 {
		return s.tx, nil
	}
	return &fakeTx{}, nil
}

type fakeQuerier struct{}

func (f *fakeQuerier) Exec(context.Context, string, ...any) (pgconn.CommandTag, error) {
	return pgconn.CommandTag{}, nil
}
func (f *fakeQuerier) Query(context.Context, string, ...any) (pgx.Rows, error) { return nil, nil }
func (f *fakeQuerier) QueryRow(context.Context, string, ...any) pgx.Row        { return nil }

func TestWithinTxCommitAndQuerierPropagation(t *testing.T) {
	ftx := &fakeTx{}
	mgr := db.NewTxWithStarter(&fakeStarter{tx: ftx})
	fallback := &fakeQuerier{}

	if db.HasTx(context.Background()) {
		t.Fatal("expected HasTx=false outside transaction")
	}
	if got := db.GetQuerier(context.Background(), fallback); got != fallback {
		t.Fatal("expected fallback querier outside transaction")
	}

	err := mgr.WithinTx(context.Background(), func(ctx context.Context) error {
		if !db.HasTx(ctx) {
			t.Fatal("expected HasTx=true inside transaction")
		}
		if got := db.GetQuerier(ctx, fallback); got != ftx {
			t.Fatal("expected active tx querier inside transaction")
		}
		return nil
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !ftx.committed || ftx.rolledBack {
		t.Fatalf("expected commit=true rollback=false, got commit=%v rollback=%v", ftx.committed, ftx.rolledBack)
	}
}

func TestWithinTxRollbackOnErrorWithCancelledContextAndBoundedTimeout(t *testing.T) {
	ftx := &fakeTx{}
	mgr := db.NewTxWithStarter(&fakeStarter{tx: ftx})
	wantErr := errors.New("boom")

	ctx, cancel := context.WithCancel(context.Background())
	err := mgr.WithinTx(ctx, func(txCtx context.Context) error {
		cancel() // simulate client disconnect mid-transaction
		return wantErr
	})
	if !errors.Is(err, wantErr) {
		t.Fatalf("expected %v, got %v", wantErr, err)
	}
	if !ftx.rolledBack || ftx.committed {
		t.Fatalf("expected rollback=true commit=false, got rollback=%v commit=%v", ftx.rolledBack, ftx.committed)
	}
	if ftx.rollbackCtxErr != nil {
		t.Fatalf("expected rollback context not to be cancelled during Rollback, got %v", ftx.rollbackCtxErr)
	}
	if !ftx.rollbackHasDeadl {
		t.Fatal("expected rollback context to have a bounded timeout deadline")
	}
}

func TestWithinTxJoinsRollbackError(t *testing.T) {
	fnErr := errors.New("query failed")
	rbErr := errors.New("rollback failed")
	ftx := &fakeTx{rollbackErr: rbErr}
	mgr := db.NewTxWithStarter(&fakeStarter{tx: ftx})

	err := mgr.WithinTx(context.Background(), func(ctx context.Context) error {
		return fnErr
	})
	if !errors.Is(err, fnErr) || !errors.Is(err, rbErr) {
		t.Fatalf("expected joined error with both fnErr and rbErr, got %v", err)
	}
}

func TestWithinTxRollbackOnPanic(t *testing.T) {
	ftx := &fakeTx{}
	mgr := db.NewTxWithStarter(&fakeStarter{tx: ftx})

	defer func() {
		if r := recover(); r == nil {
			t.Fatal("expected panic to propagate")
		}
		if !ftx.rolledBack {
			t.Fatal("expected tx.Rollback to be called on panic")
		}
		if ftx.committed {
			t.Fatal("expected tx.Commit not to be called on panic")
		}
		if !ftx.rollbackHasDeadl {
			t.Fatal("expected panic rollback to have a bounded timeout deadline")
		}
	}()

	_ = mgr.WithinTx(context.Background(), func(ctx context.Context) error {
		panic("unexpected crash")
	})
}

func TestWithinTxNestedSavepoint(t *testing.T) {
	outer := &fakeTx{}
	starter := &fakeStarter{tx: outer}
	mgr := db.NewTxWithStarter(starter)

	err := mgr.WithinTx(context.Background(), func(ctx context.Context) error {
		return mgr.WithinTx(ctx, func(innerCtx context.Context) error {
			return nil
		})
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if starter.begins != 1 {
		t.Fatalf("expected outer pool Begin once, got %d", starter.begins)
	}
	if outer.nestedBegins != 1 {
		t.Fatalf("expected 1 nested savepoint Begin on outer tx, got %d", outer.nestedBegins)
	}
}

func TestWithoutTxDetachesActiveTransaction(t *testing.T) {
	outer := &fakeTx{}
	starter := &fakeStarter{tx: outer}
	mgr := db.NewTxWithStarter(starter)
	fallback := &fakeQuerier{}

	err := mgr.WithinTx(context.Background(), func(ctx context.Context) error {
		detached := db.WithoutTx(ctx)
		if db.HasTx(detached) {
			t.Fatal("expected HasTx=false after WithoutTx")
		}
		if got := db.GetQuerier(detached, fallback); got != fallback {
			t.Fatal("expected fallback querier after WithoutTx")
		}
		return mgr.WithinTx(detached, func(indCtx context.Context) error {
			if !db.HasTx(indCtx) {
				t.Fatal("expected independent tx inside WithoutTx")
			}
			return nil
		})
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if starter.begins != 2 {
		t.Fatalf("expected independent top-level Begin after WithoutTx (2 total), got %d", starter.begins)
	}
	if outer.nestedBegins != 0 {
		t.Fatalf("expected 0 nested savepoints after WithoutTx, got %d", outer.nestedBegins)
	}
}

func TestLegacyExecNestedInsideWithinTxUsesSavepoint(t *testing.T) {
	outer := &fakeTx{}
	starter := &fakeStarter{tx: outer}
	mgr := db.NewTxWithStarter(starter)

	err := mgr.WithinTx(context.Background(), func(ctx context.Context) error {
		return mgr.Exec(ctx, func(tx pgx.Tx) error {
			if tx == nil {
				t.Fatal("expected non-nil nested tx")
			}
			return nil
		})
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if starter.begins != 1 || outer.nestedBegins != 1 {
		t.Fatalf("expected 1 pool begin and 1 savepoint begin, got pool=%d nested=%d", starter.begins, outer.nestedBegins)
	}
}
