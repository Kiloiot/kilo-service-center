package receiving

import "github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"

// NetworkCounter accepts a packet number once: the highest number and every
// used number are known, so an unused lower number is accepted, a used one
// never. Numbers up to the floor, the history before the switch to the new
// rules, are never accepted.
type NetworkCounter struct {
	history models.CounterHistory
	floor   *int64
	used    map[int64][]byte
}

// NewNetworkCounter reads the state of one setup and session with its used numbers by block.
func NewNetworkCounter(state models.CounterState, used map[int64][]byte) *NetworkCounter {
	return &NetworkCounter{history: state.History, floor: state.Floor, used: used}
}

// bitsPerByte is how many numbers one byte of a used-numbers bitmap covers.
const bitsPerByte = 8

// Used reports whether number is used.
func (c *NetworkCounter) Used(number uint32) bool {
	block, bit := int64(number)/models.CounterBlockBits, int64(number)%models.CounterBlockBits
	bitmap := c.used[block]
	return len(bitmap) > 0 && bitmap[bit/bitsPerByte]&(1<<(bit%bitsPerByte)) != 0
}

// Accept returns nil for a number that may be used and the reason otherwise.
func (c *NetworkCounter) Accept(number uint32) error {
	switch {
	case c.history == models.CounterHistoryUnknown:
		return ErrHistoryUnknown
	case c.floor != nil && int64(number) <= *c.floor:
		return ErrNumberBelowRecord
	case c.Used(number):
		return ErrNumberUsed
	}
	return nil
}

// ApplicationCounter accepts an application counter only upward; a new key starts without history.
type ApplicationCounter struct {
	history models.CounterHistory
	highest *int64
}

// NewApplicationCounter reads the state kept under one application key; nil is a key never seen.
func NewApplicationCounter(state *models.CounterState) *ApplicationCounter {
	if state == nil {
		return &ApplicationCounter{history: models.CounterHistoryEmpty}
	}
	return &ApplicationCounter{history: state.History, highest: state.Highest}
}

// Accept returns nil for a counter above the highest accepted and the reason otherwise.
func (c *ApplicationCounter) Accept(counter uint32) error {
	switch {
	case c.history == models.CounterHistoryUnknown:
		return ErrHistoryUnknown
	case c.highest != nil && int64(counter) <= *c.highest:
		return ErrCounterNotAbove
	}
	return nil
}
