package worker

import (
	"context"
	"log/slog"
	"time"

	"backend/internal/service"
)

// Scheduler runs periodic auto-release, reminder, and completion jobs.
// All work is coordinated via PostgreSQL row locks so multiple API instances remain safe.
type Scheduler struct {
	bookingSvc *service.BookingService
	interval   time.Duration
}

func NewScheduler(bookingSvc *service.BookingService, interval time.Duration) *Scheduler {
	return &Scheduler{
		bookingSvc: bookingSvc,
		interval:   interval,
	}
}

// Run executes an immediate pass on startup and then polls until ctx is cancelled.
func (s *Scheduler) Run(ctx context.Context) {
	s.runOnce(ctx)

	ticker := time.NewTicker(s.interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			slog.Info("background scheduler stopped")
			return
		case <-ticker.C:
			s.runOnce(ctx)
		}
	}
}

func (s *Scheduler) runOnce(ctx context.Context) {
	if ctx.Err() != nil {
		return
	}

	if released, err := s.bookingSvc.ProcessAutoReleases(ctx, 100); err != nil {
		slog.Error("auto-release job failed", "error", err)
	} else if released > 0 {
		slog.Info("auto-released unused bookings", "count", released)
	}

	if reminders, err := s.bookingSvc.ProcessReminders(ctx, 100); err != nil {
		slog.Error("reminder job failed", "error", err)
	} else if reminders > 0 {
		slog.Info("dispatched booking reminders", "count", reminders)
	}

	if completed, err := s.bookingSvc.ProcessCompletedBookings(ctx, 100); err != nil {
		slog.Error("completed booking job failed", "error", err)
	} else if completed > 0 {
		slog.Info("finalized completed bookings", "count", completed)
	}
}
