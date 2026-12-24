// Package receiving turns the copies of one radio transmission, however many
// base stations heard it, into one reading.
package receiving

import "errors"

// Refusals of a packet number.
var (
	ErrNumberUsed        = errors.New("packet number already used")
	ErrNumberBelowRecord = errors.New("packet number is not above the history before the switch")
	ErrHistoryUnknown    = errors.New("the numbers used before the switch are unknown")
	ErrCounterNotAbove   = errors.New("application counter is not above the highest accepted")
)
