package notification

import (
	"context"
	"log/slog"
	"time"
)

func (s *service) RunWorker(ctx context.Context) {
	if s.mailer == nil {
		return
	}

	run := func() {
		tickCtx, cancel := context.WithTimeout(ctx, 4*time.Minute)
		defer cancel()
		if _, err := s.ProcessDueReminders(tickCtx, s.now()); err != nil && ctx.Err() == nil {
			slog.Error("email reminder worker tick failed", "error", err)
		}
	}

	run()

	ticker := time.NewTicker(WorkerInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			run()
		}
	}
}
