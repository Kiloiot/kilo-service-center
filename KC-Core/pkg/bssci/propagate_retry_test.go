package bssci

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// runsOverTicks runs the status ticks of a station that refuses every propagate and returns the ticks that start a run.
func runsOverTicks(retry *propagateRetry, ticks, ceiling int) []int {
	var runs []int
	for tick := 1; tick <= ticks; tick++ {
		if retry.due() {
			runs = append(runs, tick)
			retry.failed(ceiling)
		}
	}
	return runs
}

// A station that refuses for good is synchronized after 1, 2, 4 ... ticks up to the ceiling, not on every tick.
func TestAStationThatAlwaysRefusesIsRetriedWithGrowingWaits(t *testing.T) {
	var retry propagateRetry
	retry.failed(8)

	assert.Equal(t, []int{1, 3, 7, 15, 23, 31, 39}, runsOverTicks(&retry, 40, 8))
}

// A tick that finds nothing refused since the last run ends the backoff.
func TestTheBackoffEndsWhenARunIsNotRefused(t *testing.T) {
	var retry propagateRetry
	retry.failed(8)
	require.True(t, retry.due())
	retry.failed(8)
	require.False(t, retry.due(), "the second run waits one tick")
	require.True(t, retry.due())

	assert.False(t, retry.due(), "nothing was refused since the last run")
	retry.failed(8)
	assert.True(t, retry.due(), "a new refusal starts again with a wait of one tick")
}

// The owner is told of a refused decision once per connection.
func TestTheOwnerIsToldOfARefusedDecisionOnce(t *testing.T) {
	var retry propagateRetry
	decidedAt := time.Date(2027, 1, 2, 3, 4, 5, 0, time.UTC)
	record := PropagatedEndpoint{EUI: 7, DecidedAt: &decidedAt, SetupNumber: 1, SessionNumber: 2}
	kind := attachPropagateRejection
	assert.True(t, retry.firstRefusal(refusalKey(kind, record)))
	assert.False(t, retry.firstRefusal(refusalKey(kind, record)), "the same decision again")

	record.SessionNumber = 3
	assert.True(t, retry.firstRefusal(refusalKey(kind, record)), "a new decision is told again")
	assert.True(t, retry.firstRefusal(refusalKey(detachPropagateRejection, record)), "a detach of the same endpoint is its own decision")
}

// A refused propagate is synchronized again on a status tick and only once per refusal.
func TestARefusedPropagateIsSynchronizedAgainOnTheNextStatusTick(t *testing.T) {
	server := newResumeReissueServer(t)
	reconciler := &stationReconciler{}
	server.propagationSvc = reconciler
	session := newResumeSession(&countingConn{}, nil)
	session.DbSessionID = 7

	server.retryFailedPropagates(session)
	assert.Empty(t, reconciler.reconciled(), "nothing was refused")

	server.propagateFailed(session)
	server.retryFailedPropagates(session)
	server.retryFailedPropagates(session)

	stations := reconciler.reconciled()
	assert.Len(t, stations, 1, "one retry per refusal")
	assert.Equal(t, int64(7), stations[0].DatabaseSessionID)
}

// A retry that meets a run in progress is asked for again: the record it is for may lie behind that run.
func TestARetryThatMeetsARunInProgressIsMadeOnTheNextTick(t *testing.T) {
	server := newResumeReissueServer(t)
	reconciler := &stationReconciler{busy: true}
	server.propagationSvc = reconciler
	session := newResumeSession(&countingConn{}, nil)
	server.propagateFailed(session)
	server.retryFailedPropagates(session)

	reconciler.busy = false
	server.retryFailedPropagates(session)
	server.retryFailedPropagates(session)

	assert.Len(t, reconciler.reconciled(), 2, "the run that was skipped is made up for once")
}
