package trafficlimit

import (
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/stretchr/testify/assert"
)

type fakeClock struct{ now time.Time }

func (c *fakeClock) Now() time.Time { return c.now }

type recorded map[Outcome]int

func (r recorded) Observe(_ Class, outcome Outcome) { r[outcome]++ }

const (
	uplink  = Class("uplink")
	attach  = Class("attach")
	station = uint64(0x70B3D59CD0000001)
	other   = uint64(0x70B3D59CD0000002)

	quarterSecond  = 250 * time.Millisecond
	reconnectTakes = 10 * time.Millisecond
)

func newClock() *fakeClock { return &fakeClock{now: time.Unix(1_700_000_000, 0)} }

func limiter(enforce bool, clk *fakeClock, seen recorded) *Limiter {
	return New(map[Class]Rate{uplink: {PerSecond: 2, Burst: 3}}, enforce, clk, seen)
}

func TestLimiter_ABurstWithinTheBucketIsAdmittedAndTheNextFrameRefused(t *testing.T) {
	clk, seen := newClock(), recorded{}
	l := limiter(true, clk, seen)

	for i := 0; i < 3; i++ {
		assert.True(t, l.Admit(station, uplink), "frame %d of the burst", i+1)
	}
	assert.False(t, l.Admit(station, uplink))
	assert.Equal(t, recorded{Admitted: 3, Refused: 1}, seen)
}

func TestLimiter_SustainedExcessIsRefusedAtTheRefillRate(t *testing.T) {
	clk := newClock()
	l := limiter(true, clk, recorded{})
	for i := 0; i < 3; i++ {
		l.Admit(station, uplink)
	}

	admitted := 0
	for i := 0; i < 20; i++ {
		clk.now = clk.now.Add(quarterSecond)
		if l.Admit(station, uplink) {
			admitted++
		}
	}

	assert.Equal(t, 10, admitted, "five seconds at two frames a second")
}

func TestLimiter_AStationRecoversAfterQuietTime(t *testing.T) {
	clk := newClock()
	l := limiter(true, clk, recorded{})
	for i := 0; i < 4; i++ {
		l.Admit(station, uplink)
	}
	assert.False(t, l.Admit(station, uplink))

	clk.now = clk.now.Add(time.Minute)

	for i := 0; i < 3; i++ {
		assert.True(t, l.Admit(station, uplink))
	}
	assert.False(t, l.Admit(station, uplink), "the refill never lifts the bucket above its burst")
}

func TestLimiter_StationsAndClassesHaveSeparateBudgets(t *testing.T) {
	clk := newClock()
	l := New(map[Class]Rate{uplink: {PerSecond: 1, Burst: 1}, attach: {PerSecond: 1, Burst: 1}}, true, clk, nil)

	assert.True(t, l.Admit(station, uplink))
	assert.False(t, l.Admit(station, uplink))
	assert.True(t, l.Admit(other, uplink), "another station keeps its own budget")
	assert.True(t, l.Admit(station, attach), "another class keeps its own budget")
}

func TestLimiter_WithoutEnforcementEveryFrameIsAdmittedAndExcessIsCounted(t *testing.T) {
	clk, seen := newClock(), recorded{}
	l := limiter(false, clk, seen)

	for i := 0; i < 5; i++ {
		assert.True(t, l.Admit(station, uplink))
	}

	assert.Equal(t, recorded{Admitted: 3, WouldRefuse: 2}, seen)
}

func TestLimiter_ADefaultClassWithNoThresholdIsOnlyCounted(t *testing.T) {
	seen := recorded{}
	l := New(map[Class]Rate{uplink: {}}, true, newClock(), seen)

	for i := 0; i < 1000; i++ {
		assert.True(t, l.Admit(station, uplink))
	}
	assert.True(t, l.Admit(station, attach), "a class without an entry has no budget")
	assert.Equal(t, recorded{Admitted: 1001}, seen)
}

func TestLimiter_AReconnectDoesNotRefillTheBudget(t *testing.T) {
	clk := newClock()
	l := limiter(true, clk, recorded{})
	for i := 0; i < 3; i++ {
		l.Admit(station, uplink)
	}

	clk.now = clk.now.Add(reconnectTakes)

	assert.False(t, l.Admit(station, uplink), "the budget belongs to the station, not to its connection")
}

func TestLimiter_SweepForgetsStationsThatRefilledCompletely(t *testing.T) {
	clk := newClock()
	l := New(map[Class]Rate{uplink: {PerSecond: 2, Burst: 3}}, true, clk, nil)
	l.Admit(station, uplink)

	clk.now = clk.now.Add(time.Hour)
	l.mu.Lock()
	l.sweep(clk.now)
	left := len(l.buckets)
	l.mu.Unlock()

	assert.Zero(t, left)
}

func TestPrometheusObserver_CountsEachOutcomePerClass(t *testing.T) {
	reg := prometheus.NewRegistry()
	obs, err := NewPrometheusObserver(reg)
	assert.NoError(t, err)
	l := New(map[Class]Rate{uplink: {PerSecond: 1, Burst: 1}}, false, newClock(), obs)

	l.Admit(station, uplink)
	l.Admit(station, uplink)
	l.Admit(station, uplink)

	assert.Equal(t, 1.0, testutil.ToFloat64(obs.frames.WithLabelValues("uplink", "admitted")))
	assert.Equal(t, 2.0, testutil.ToFloat64(obs.frames.WithLabelValues("uplink", "would_refuse")))
}
