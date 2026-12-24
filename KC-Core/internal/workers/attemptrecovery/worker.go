// Package attemptrecovery returns the commands whose attempt was prepared but never handed over, after a crash
// or a failed handover (a prepared attempt was never written, so burning it and sending the command again is
// always safe), and settles the attempts handed over to a station from what the station and the endpoint answered.
package attemptrecovery

import (
	"context"
	"time"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/logger"
)

// Attempts is what the worker needs of the attempt store.
type Attempts interface {
	BurnStalePrepared(ctx context.Context, before time.Time) (int64, error)
	SettleAttempts(ctx context.Context, lateAcknowledgmentsSince time.Time) (int64, error)
}

// Worker is the recovery loop.
type Worker struct {
	attempts Attempts
	log      logger.Logger
	now      func() time.Time
}

// NewWorker creates the worker.
func NewWorker(attempts Attempts, log logger.Logger, now func() time.Time) (*Worker, error) {
	if attempts == nil || log == nil || now == nil {
		return nil, errMissingDependency
	}
	return &Worker{attempts: attempts, log: log, now: now}, nil
}

// SweepOnce burns the attempts that stayed prepared longer than the grace period and settles the handed-over ones.
func (w *Worker) SweepOnce(ctx context.Context) {
	w.settle(ctx)
	burned, err := w.attempts.BurnStalePrepared(ctx, w.now().Add(-gracePeriod))
	switch {
	case err != nil:
		w.log.ErrorContext(ctx, LogRecoverySweepFailed, logger.FieldError, err)
	case burned > 0:
		w.log.WarnContext(ctx, LogPreparedAttemptsBurned, logger.FieldCount, burned)
	}
}

// Start runs the sweep at start and then every interval; the returned stop waits for the sweep in flight.
func (w *Worker) Start(parent context.Context) (stop func()) {
	ctx, cancel := context.WithCancel(parent)
	done := make(chan struct{})
	go func() {
		defer close(done)
		w.SweepOnce(ctx)
		ticker := time.NewTicker(sweepInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				w.SweepOnce(ctx)
			}
		}
	}()
	return func() {
		cancel()
		<-done
	}
}

func (w *Worker) settle(ctx context.Context) {
	settled, err := w.attempts.SettleAttempts(ctx, w.now().Add(-lateAcknowledgmentWindow))
	switch {
	case err != nil:
		w.log.ErrorContext(ctx, LogSettleSweepFailed, logger.FieldError, err)
	case settled > 0:
		w.log.InfoContext(ctx, LogAttemptsSettled, logger.FieldCount, settled)
	}
}
