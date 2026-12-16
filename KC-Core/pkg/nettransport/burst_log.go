package nettransport

import (
	"context"
	"sync"
	"time"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/logger"
)

// burstLog writes the first event of a quiet period at once and every later
// one as a single line per window carrying their count and the latest peer
// and error, so a flood of connections cannot flood the log.
type burstLog struct {
	log       logger.Logger
	message   string
	component string
	window    time.Duration

	mu       sync.Mutex
	open     bool
	held     int
	remote   string
	err      error
	timer    *time.Timer
	finished bool
}

func newBurstLog(log logger.Logger, message, component string, window time.Duration) *burstLog {
	return &burstLog{log: log, message: message, component: component, window: window}
}

// note records one event from remote.
func (b *burstLog) note(ctx context.Context, remote string, err error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.finished {
		return
	}
	if b.open {
		b.held++
		b.remote, b.err = remote, err
		return
	}
	b.open = true
	b.write(ctx, 1, remote, err)
	b.timer = time.AfterFunc(b.window, func() { b.flush(ctx) })
}

// flush writes the events held back in the window that just ended; a window
// without any closes the burst.
func (b *burstLog) flush(ctx context.Context) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.finished {
		return
	}
	if b.held == 0 {
		b.open = false
		return
	}
	b.write(ctx, b.held, b.remote, b.err)
	b.held, b.remote, b.err = 0, "", nil
	b.timer = time.AfterFunc(b.window, func() { b.flush(ctx) })
}

// finish writes what the current window held back and stops the timer.
func (b *burstLog) finish(ctx context.Context) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.finished {
		return
	}
	b.finished = true
	if b.timer != nil {
		b.timer.Stop()
	}
	if b.held > 0 {
		b.write(ctx, b.held, b.remote, b.err)
	}
}

func (b *burstLog) write(ctx context.Context, count int, remote string, err error) {
	fields := []interface{}{logger.FieldComponent, b.component, logger.FieldCount, count, logger.FieldRemote, remote}
	if err != nil {
		fields = append(fields, logger.FieldError, err)
	}
	b.log.WarnContext(ctx, b.message, fields...)
}
