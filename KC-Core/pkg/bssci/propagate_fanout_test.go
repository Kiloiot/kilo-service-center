package bssci

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A propagate reaches every station of the radio network (BSSCI §5.8, §5.9)
// on a bounded number of workers: a station that does not take its propagate
// holds one worker for at most propagateStationTimeout and never the others.
func TestFanOutBoundsWorkersAndEachStationsWait(t *testing.T) {
	server := &Server{}
	const stations = 3 * propagateFanoutWorkers
	sessionIDs := make([]string, stations)
	for i := range sessionIDs {
		sessionIDs[i] = fmt.Sprintf("station-%02d", i)
	}
	stuck := sessionIDs[0]
	release := make(chan struct{})
	othersDone := make(chan struct{})
	var (
		inFlight, peak atomic.Int64
		finished       atomic.Int64
		deadlineMu     sync.Mutex
		latestDeadline time.Time
	)
	errStuck := errors.New("station did not take the propagate")

	started := time.Now()
	done := make(chan []error)
	go func() {
		done <- server.fanOut(sessionIDs, func(ctx context.Context, sessionID string) error {
			now := inFlight.Add(1)
			defer inFlight.Add(-1)
			for {
				seen := peak.Load()
				if now <= seen || peak.CompareAndSwap(seen, now) {
					break
				}
			}
			deadline, ok := ctx.Deadline()
			assert.True(t, ok, "every send is bounded")
			deadlineMu.Lock()
			if deadline.After(latestDeadline) {
				latestDeadline = deadline
			}
			deadlineMu.Unlock()
			if sessionID == stuck {
				<-release
				return errStuck
			}
			time.Sleep(time.Millisecond)
			if finished.Add(1) == stations-1 {
				close(othersDone)
			}
			return nil
		})
	}()

	select {
	case <-othersDone:
	case <-time.After(propagateStationTimeout / 2):
		t.Fatal("the other stations waited for the stuck one")
	}
	close(release)
	errs := <-done

	require.Len(t, errs, 1, "only the stuck station failed")
	assert.ErrorIs(t, errs[0], errStuck)
	assert.Contains(t, errs[0].Error(), stuck, "the failure names its station")
	assert.LessOrEqual(t, peak.Load(), int64(propagateFanoutWorkers), "no more sends than workers at once")
	assert.Greater(t, peak.Load(), int64(1), "the stations are sent to concurrently")
	assert.False(t, latestDeadline.After(started.Add(propagateStationTimeout+time.Second)),
		"no send may wait longer than propagateStationTimeout")
}
