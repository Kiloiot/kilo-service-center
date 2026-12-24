// Package trafficlimit budgets the frames a base station may open per class
// with one token bucket per station and class.
package trafficlimit

import (
	"sync"
	"time"

	"github.com/Kiloiot/kilo-service-center/pkg/clock"
)

// Class names a family of frames that share one budget.
type Class string

// Rate is the budget of one class: PerSecond tokens refill a bucket that
// holds at most Burst. A zero PerSecond sets no threshold, so the class is
// only counted.
type Rate struct {
	PerSecond float64
	Burst     int
}

// Outcome is what the limiter did with one frame.
type Outcome string

const (
	// Admitted says the frame was within its budget or its class has none.
	Admitted Outcome = "admitted"
	// WouldRefuse says the frame is over budget and was let through because enforcement is off.
	WouldRefuse Outcome = "would_refuse"
	// Refused says the frame is over budget and enforcement is on.
	Refused Outcome = "refused"
)

// Observer is told each decision, for metrics.
type Observer interface {
	Observe(class Class, outcome Outcome)
}

// sweepEvery is how many decisions pass between sweeps of idle full buckets.
const sweepEvery = 1024

type bucketKey struct {
	station uint64
	class   Class
}

type bucket struct {
	tokens float64
	at     time.Time
}

// Limiter decides, per station and class, whether a frame is within budget.
type Limiter struct {
	clock    clock.Clock
	rates    map[Class]Rate
	enforce  bool
	observer Observer

	mu      sync.Mutex
	buckets map[bucketKey]*bucket
	decided int
}

// New builds a limiter. Without enforce no frame is refused: frames over
// budget are admitted and reported as WouldRefuse. A nil observer drops the
// reports.
func New(rates map[Class]Rate, enforce bool, clk clock.Clock, observer Observer) *Limiter {
	return &Limiter{clock: clk, rates: rates, enforce: enforce, observer: observer, buckets: make(map[bucketKey]*bucket)}
}

// Admit takes one token of the station's budget for the class and reports
// whether the frame may proceed.
func (l *Limiter) Admit(station uint64, class Class) bool {
	outcome := l.decide(station, class)
	if l.observer != nil {
		l.observer.Observe(class, outcome)
	}
	return outcome != Refused
}

func (l *Limiter) decide(station uint64, class Class) Outcome {
	rate, limited := l.rates[class]
	if !limited || rate.PerSecond <= 0 {
		return Admitted
	}
	now := l.clock.Now()
	l.mu.Lock()
	defer l.mu.Unlock()
	l.decided++
	if l.decided%sweepEvery == 0 {
		l.sweep(now)
	}
	key := bucketKey{station: station, class: class}
	b, ok := l.buckets[key]
	if !ok {
		b = &bucket{tokens: float64(rate.Burst), at: now}
		l.buckets[key] = b
	}
	b.refill(rate, now)
	if b.tokens >= 1 {
		b.tokens--
		return Admitted
	}
	if l.enforce {
		return Refused
	}
	return WouldRefuse
}

func (b *bucket) refill(rate Rate, now time.Time) {
	if elapsed := now.Sub(b.at).Seconds(); elapsed > 0 {
		b.tokens = min(float64(rate.Burst), b.tokens+elapsed*rate.PerSecond)
	}
	b.at = now
}

// sweep drops the buckets that have refilled completely: a station that
// stopped sending needs no state, and its next frame starts a full one.
func (l *Limiter) sweep(now time.Time) {
	for key, b := range l.buckets {
		b.refill(l.rates[key.class], now)
		if b.tokens >= float64(l.rates[key.class].Burst) {
			delete(l.buckets, key)
		}
	}
}
