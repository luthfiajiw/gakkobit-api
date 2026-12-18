package league

import (
	"context"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"nihon-no-hikari-api/pkg/db"
)

type Service struct {
	tx   db.WithTx
	repo Repository
}

func NewService(tx db.WithTx, repo Repository) *Service { return &Service{tx: tx, repo: repo} }

func (s *Service) withLock(ctx context.Context, work func(Repository) error) error {
	return s.tx.Exec(ctx, func(tx pgx.Tx) error {
		repo := s.repo.UseTx(tx)
		if err := repo.lock(ctx); err != nil {
			return err
		}
		return work(repo)
	})
}

func (s *Service) setParticipation(ctx context.Context, user uuid.UUID, enabled bool) error {
	return s.withLock(ctx, func(r Repository) error { return r.participation(ctx, user, enabled) })
}

func (s *Service) RunWorker(ctx context.Context) {
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	for {
		if err := s.withLock(ctx, func(r Repository) error { return r.process(ctx) }); err != nil && ctx.Err() == nil {
			slog.Error("weekly league worker", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
