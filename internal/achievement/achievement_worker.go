package achievement

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

type pendingRefresh struct {
	user       uuid.UUID
	queued     time.Time
	historical bool
}

func (s *Service) RunWorker(ctx context.Context) {
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	for ctx.Err() == nil {
		if s.tx != nil {
			processed, err := s.reconcileNext(ctx)
			if err != nil && ctx.Err() == nil {
				slog.Error("achievement reconciliation", "error", err)
			}
			if processed && err == nil {
				continue
			}
		} else {
			tickCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
			pending, err := s.repo.pending(tickCtx)
			if err != nil && ctx.Err() == nil {
				slog.Error("achievement queue", "error", err)
			}
			for _, refresh := range pending {
				if ctx.Err() != nil {
					cancel()
					return
				}
				if err := s.reconcile(tickCtx, refresh); err != nil {
					slog.Error("achievement reconciliation", "user_id", refresh.user, "error", err)
				}
			}
			cancel()
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

func (s *Service) reconcileNext(ctx context.Context) (bool, error) {
	itemCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	var processed bool
	err := s.tx.WithinTx(itemCtx, func(txCtx context.Context) error {
		refresh, err := s.repo.claimNextPending(txCtx)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		processed = true
		return s.reconcile(txCtx, refresh)
	})
	return processed, err
}

func (s *Service) reconcile(ctx context.Context, refresh pendingRefresh) error {
	if refresh.historical {
		if err := s.repo.historicalCourses(ctx, refresh.user); err != nil {
			return err
		}
	}
	if _, err := s.evaluate(ctx, refresh.user, refresh.historical); err != nil {
		return err
	}
	return s.repo.dequeue(ctx, refresh.user, refresh.queued)
}

func (r Repository) pending(ctx context.Context) ([]pendingRefresh, error) {
	rows, err := r.querier(ctx).Query(ctx, `
        SELECT user_id,queued_at,historical FROM achievement_refresh_queue ORDER BY queued_at,user_id LIMIT 100
    `)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var pending []pendingRefresh
	for rows.Next() {
		var next pendingRefresh
		if err := rows.Scan(&next.user, &next.queued, &next.historical); err != nil {
			return nil, err
		}
		pending = append(pending, next)
	}
	return pending, rows.Err()
}

func (r Repository) historicalCourses(ctx context.Context, user uuid.UUID) error {
	_, err := r.querier(ctx).Exec(ctx, `
        SELECT record_course_completion($1,course_id) FROM (
            SELECT DISTINCT m.course_id
            FROM user_module_progress p JOIN modules m ON m.id=p.module_id
            WHERE p.user_id=$1 AND p.status='completed'
        ) active_courses ORDER BY course_id
    `, user)
	return err
}
