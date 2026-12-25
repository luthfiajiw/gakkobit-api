package league

import (
	"context"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"nihon-no-hikari-api/pkg/db"
)

type Service struct {
	tx   db.TxManager
	repo Repository
}

func NewService(tx db.TxManager, repo Repository) *Service { return &Service{tx: tx, repo: repo} }

func (s *Service) withLock(ctx context.Context, work func(ctx context.Context) error) error {
	return s.tx.WithinTx(ctx, func(ctx context.Context) error {
		if err := s.repo.lock(ctx); err != nil {
			return err
		}
		return work(ctx)
	})
}

func (s *Service) GetBoard(ctx context.Context, user uuid.UUID) (Board, error) {
	return s.repo.board(ctx, user)
}

func (s *Service) GetHistory(ctx context.Context, user uuid.UUID) ([]Result, error) {
	return s.repo.history(ctx, user)
}

func (s *Service) SetParticipation(ctx context.Context, user uuid.UUID, enabled bool) error {
	return s.setParticipation(ctx, user, enabled)
}

func (s *Service) setParticipation(ctx context.Context, user uuid.UUID, enabled bool) error {
	return s.withLock(ctx, func(ctx context.Context) error { return s.repo.participation(ctx, user, enabled) })
}

func (s *Service) RunWorker(ctx context.Context) {
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	for {
		tickCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		if err := s.withLock(tickCtx, func(txCtx context.Context) error { return s.repo.process(txCtx) }); err != nil && ctx.Err() == nil {
			slog.Error("weekly league worker", "error", err)
		}
		cancel()
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
