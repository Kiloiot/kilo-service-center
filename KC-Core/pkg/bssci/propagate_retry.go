package bssci

import (
	"fmt"
	"sync"
	"time"
)

// propagateRetry schedules the synchronization of a station again after a
// propagate was refused or could not be written. Each run that ends in a
// failure doubles the number of status ticks to wait, up to a ceiling; a tick
// that finds no failure since the last run starts over. It also remembers
// which refused decisions the owner has already been told about on this
// connection.
type propagateRetry struct {
	mu        sync.Mutex
	pending   bool
	counted   bool
	streak    int
	remaining int
	known     bool
	told      map[string]struct{}
}

// failed asks for another run after the backoff; maxWait is the ceiling in ticks.
func (r *propagateRetry) failed(maxWait int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.pending = true
	if r.counted {
		return
	}
	r.counted = true
	r.streak++
	r.remaining = backoffTicks(r.streak, maxWait)
}

// askForRun asks for one more run on the next tick without lengthening the backoff.
func (r *propagateRetry) askForRun() {
	r.mu.Lock()
	r.pending = true
	r.mu.Unlock()
}

// due reports whether the tick starts a run; a tick that finds nothing asked for ends the backoff.
func (r *propagateRetry) due() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.pending {
		r.streak = 0
		return false
	}
	if r.remaining > 0 {
		r.remaining--
		return false
	}
	r.pending = false
	r.counted = false
	return true
}

// firstRefusal reports whether the refusal of this decision is the first on this connection.
func (r *propagateRetry) firstRefusal(decision string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, seen := r.told[decision]; seen {
		return false
	}
	if r.told == nil {
		r.told = make(map[string]struct{})
	}
	r.told[decision] = struct{}{}
	return true
}

// stateKnown reports a cached answer that the service center knows what the station holds.
func (r *propagateRetry) stateKnown() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.known
}

func (r *propagateRetry) markStateKnown() {
	r.mu.Lock()
	r.known = true
	r.mu.Unlock()
}

// backoffTicks is the number of ticks skipped before the run that follows the streak-th failing run.
func backoffTicks(streak, maxWait int) int {
	wait := 1
	for step := 1; step < streak && wait < maxWait; step++ {
		wait += wait
	}
	if wait > maxWait {
		wait = maxWait
	}
	return wait - 1
}

// refusalKey names a decision for the once-per-connection record of its refusal.
func refusalKey(kind propagateRejection, record PropagatedEndpoint) string {
	var decidedAt int64
	if record.DecidedAt != nil {
		decidedAt = record.DecidedAt.UnixNano()
	}
	return fmt.Sprintf("%s|%d|%d|%d|%d", kind.operationType, record.EUI, decidedAt, record.SetupNumber, record.SessionNumber)
}

// retryCeilingTicks is how many status ticks make up the longest wait between retries.
func (s *Server) retryCeilingTicks() int {
	ticks := int(maxPropagateRetryWait / s.config.statusRequestInterval())
	if ticks < 1 {
		return 1
	}
	return ticks
}

// propagateFailed asks for the station to be synchronized again after a refused or lost propagate.
func (s *Server) propagateFailed(session *Session) {
	session.retry.failed(s.retryCeilingTicks())
}

// maxPropagateRetryWait is the longest wait between synchronizations of one connection.
const maxPropagateRetryWait = time.Hour
