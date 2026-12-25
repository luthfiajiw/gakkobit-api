package db

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

const rollbackTimeout = 5 * time.Second

// Querier abstracts database query execution across *pgxpool.Pool and pgx.Tx.
type Querier interface {
	Exec(ctx context.Context, sql string, arguments ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// TxStarter abstracts starting a transaction (implemented by *pgxpool.Pool and pgx.Tx).
type TxStarter interface {
	Begin(ctx context.Context) (pgx.Tx, error)
}

// TxManager executes a function within a database transaction propagated via context.
// This is the preferred transaction boundary abstraction for all services.
type TxManager interface {
	WithinTx(ctx context.Context, fn func(ctx context.Context) error) error
}

// WithTx is the legacy explicit-transaction interface kept for backward compatibility
// while existing modules migrate incrementally to TxManager (WithinTx + GetQuerier).
type WithTx interface {
	Exec(ctx context.Context, fn func(tx pgx.Tx) error) error
}

type txContextKey struct{}

// Tx implements both TxManager (WithinTx) and legacy WithTx (Exec) backed by a TxStarter.
type Tx struct {
	Pool    *pgxpool.Pool
	starter TxStarter
}

// NewTx creates a transaction manager backed by the provided pgxpool.Pool.
func NewTx(pool *pgxpool.Pool) *Tx {
	return &Tx{Pool: pool, starter: pool}
}

// NewTxWithStarter creates a transaction manager using a custom TxStarter (useful for testing).
func NewTxWithStarter(starter TxStarter) *Tx {
	return &Tx{starter: starter}
}

func (t *Tx) resolveStarter(ctx context.Context) TxStarter {
	if parentTx, ok := ctx.Value(txContextKey{}).(pgx.Tx); ok && parentTx != nil {
		return parentTx
	}
	if t.starter != nil {
		return t.starter
	}
	return t.Pool
}

func rollbackWithTimeout(ctx context.Context, tx pgx.Tx) error {
	rbCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), rollbackTimeout)
	defer cancel()
	return tx.Rollback(rbCtx)
}

// WithinTx runs fn inside a database transaction propagated via ctx.
// If ctx already contains an active transaction, pgx starts a nested savepoint via
// parentTx.Begin(ctx) on the same connection (avoiding pool exhaustion / self-deadlock).
// Rollback is guaranteed on error or panic using a bounded non-cancelled context.
func (t *Tx) WithinTx(ctx context.Context, fn func(ctx context.Context) error) (err error) {
	tx, err := t.resolveStarter(ctx).Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}

	committed := false
	defer func() {
		if p := recover(); p != nil {
			_ = rollbackWithTimeout(ctx, tx)
			panic(p)
		}
		if !committed {
			rbErr := rollbackWithTimeout(ctx, tx)
			if rbErr != nil && !errors.Is(rbErr, pgx.ErrTxClosed) {
				err = errors.Join(err, fmt.Errorf("rollback tx: %w", rbErr))
			}
		}
	}()

	txCtx := context.WithValue(ctx, txContextKey{}, tx)
	if err = fn(txCtx); err != nil {
		return err
	}

	if err = tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit tx: %w", err)
	}
	committed = true
	return nil
}

// Exec implements the legacy WithTx interface. If ctx already carries an active
// transaction from WithinTx, it starts a nested savepoint on that transaction.
func (t *Tx) Exec(ctx context.Context, fn func(tx pgx.Tx) error) (err error) {
	tx, err := t.resolveStarter(ctx).Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}

	committed := false
	defer func() {
		if p := recover(); p != nil {
			_ = rollbackWithTimeout(ctx, tx)
			panic(p)
		}
		if !committed {
			rbErr := rollbackWithTimeout(ctx, tx)
			if rbErr != nil && !errors.Is(rbErr, pgx.ErrTxClosed) {
				err = errors.Join(err, fmt.Errorf("rollback tx: %w", rbErr))
			}
		}
	}()

	if err = fn(tx); err != nil {
		return err
	}

	if err = tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit tx: %w", err)
	}
	committed = true
	return nil
}

// GetQuerier returns the active transaction from ctx if present, otherwise returns fallback.
func GetQuerier(ctx context.Context, fallback Querier) Querier {
	if tx, ok := ctx.Value(txContextKey{}).(pgx.Tx); ok && tx != nil {
		return tx
	}
	return fallback
}

// WithoutTx returns a derived context with any active transaction detached.
// Use this only for writes (e.g. audit/failure logs) that must commit independently
// of an enclosing WithinTx rollback.
func WithoutTx(ctx context.Context) context.Context {
	return context.WithValue(ctx, txContextKey{}, nil)
}

// HasTx reports whether ctx currently carries an active database transaction.
func HasTx(ctx context.Context) bool {
	tx, ok := ctx.Value(txContextKey{}).(pgx.Tx)
	return ok && tx != nil
}
