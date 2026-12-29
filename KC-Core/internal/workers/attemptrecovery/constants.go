package attemptrecovery

import (
	"errors"
	"time"
)

const (
	// sweepInterval is how often prepared attempts that were left behind are looked for.
	sweepInterval = 30 * time.Second
	// gracePeriod is how long a prepared attempt may take to be handed over before it counts as left behind.
	gracePeriod = 2 * time.Minute
	// lateAcknowledgmentWindow is how long after an attempt settled the endpoint's acknowledgment is still recorded on it;
	// the endpoint acknowledges with a later reading, whose spacing the protocol does not bound, so an hour keeps the sweep from rescanning every settled attempt.
	lateAcknowledgmentWindow = time.Hour
)

// Log messages owned by the attempt recovery worker.
const (
	LogRecoverySweepFailed    = "recovery of prepared command attempts failed"
	LogSettleSweepFailed      = "settling of handed-over command attempts failed"
	LogAttemptsSettled        = "handed-over command attempts were settled from the answers of stations and endpoints"
	LogPreparedAttemptsBurned = "prepared command attempts were left behind and burned; their commands are pending again"
)

var errMissingDependency = errors.New("attempt recovery worker: missing dependency")
