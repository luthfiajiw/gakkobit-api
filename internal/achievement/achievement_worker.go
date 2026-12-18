package achievement

import (
	"context"
	"log/slog"
	"time"

	"github.com/google/uuid"
)

type pendingRefresh struct {
	user       uuid.UUID
	queued     time.Time
	historical bool
}

func (s *Service) RunWorker(ctx context.Context) {
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	for {
		pending, err := s.repo.pending(ctx)
		if err != nil && ctx.Err() == nil {
			slog.Error("achievement queue", "error", err)
		}
		for _, refresh := range pending {
			if ctx.Err() != nil {
				return
			}
			if err := s.reconcile(ctx, refresh); err != nil {
				slog.Error("achievement reconciliation", "user_id", refresh.user, "error", err)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

func (s *Service) reconcile(ctx context.Context, refresh pendingRefresh) error {
	if refresh.historical {
		if err := s.repo.historicalCourses(ctx, refresh.user); err != nil {
			return err
		}
	}
	_, err := s.evaluate(ctx, refresh.user, refresh.historical)
	if err != nil {
		return err
	}
	_, err = s.repo.q.Exec(ctx, `
        DELETE FROM achievement_refresh_queue WHERE user_id=$1 AND queued_at<=$2
    `, refresh.user, refresh.queued)
	return err
}

func (r Repository) pending(ctx context.Context) ([]pendingRefresh, error) {
	rows, err := r.q.Query(ctx, `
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
	_, err := r.q.Exec(ctx, `
        SELECT record_course_completion($1,course_id) FROM (
            SELECT DISTINCT m.course_id
            FROM user_module_progress p JOIN modules m ON m.id=p.module_id
            WHERE p.user_id=$1 AND p.status='completed'
        ) active_courses ORDER BY course_id
    `, user)
	return err
}
