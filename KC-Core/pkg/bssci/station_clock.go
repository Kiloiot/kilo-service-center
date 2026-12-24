package bssci

import (
	"sync"
	"time"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/scheduler"
)

// maxUnansweredStatusRequests bounds the send times kept for status requests the station never answered.
const maxUnansweredStatusRequests = 8

// stationClock keeps the newest clock sample of one station connection; a new connection has none.
type stationClock struct {
	mu     sync.Mutex
	sent   map[int64]time.Time
	latest *scheduler.ClockSample
}

func (c *stationClock) requested(opID int64, at time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.sent == nil || len(c.sent) >= maxUnansweredStatusRequests {
		c.sent = make(map[int64]time.Time)
	}
	c.sent[opID] = at
}

// answered samples the clock from the answer to a request sent on this connection; any other answer samples nothing.
func (c *stationClock) answered(opID int64, received time.Time, stationUnixNano int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	sent, known := c.sent[opID]
	if !known {
		return
	}
	delete(c.sent, opID)
	sample := scheduler.SampleClock(sent, received, stationUnixNano)
	c.latest = &sample
}

// ClockSample is the newest sample of the station's clock on this connection.
func (s *Session) ClockSample() (scheduler.ClockSample, bool) {
	s.clockSamples.mu.Lock()
	defer s.clockSamples.mu.Unlock()
	if s.clockSamples.latest == nil {
		return scheduler.ClockSample{}, false
	}
	return *s.clockSamples.latest, true
}
