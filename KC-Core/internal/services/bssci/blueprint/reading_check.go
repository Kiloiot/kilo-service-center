package blueprint

import (
	"context"
	"sync"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/blueprint"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

// ReadingCounters is the counter side of a decoder that only checks: it records what a copy would use and writes
// nothing, because every counter is judged and used up when its transmission is decided.
type ReadingCounters struct{}

// NewReadingCounters creates the counters of a decoder that checks without writing.
func NewReadingCounters() *ReadingCounters { return &ReadingCounters{} }

// Get returns no count: the decision judges the network and the application counter under the endpoint's lock.
func (c *ReadingCounters) Get(context.Context, int64, int64, models.PacketCounterKind) (*models.ApplicationPacketCounter, error) {
	return nil, storage.ErrNotFound
}

// Advance notes what the copy would use, in the probe of the check running, and always succeeds.
func (c *ReadingCounters) Advance(ctx context.Context, counter *models.ApplicationPacketCounter) (bool, error) {
	if probe := probeOf(ctx); probe != nil {
		probe.note(counter)
	}
	return true, nil
}

// FirstHeard knows no number: the decision judges it with every number the session used.
func (c *ReadingCounters) FirstHeard(context.Context, int64, int64, uint32) (*models.HeardPacketNumber, error) {
	return nil, storage.ErrNotFound
}

type probeKey struct{}

// checkProbe collects what one check learned while the decoder opened the payload.
type checkProbe struct {
	mu            sync.Mutex
	authenticated bool
	verified      bool
	counter       *models.ApplicationPacketCounter
}

func probeOf(ctx context.Context) *checkProbe {
	probe, _ := ctx.Value(probeKey{}).(*checkProbe)
	return probe
}

func (p *checkProbe) note(counter *models.ApplicationPacketCounter) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.verified = true
	if counter.Kind == models.PacketCounterApplication {
		p.counter = counter
	}
}

func (p *checkProbe) setAuthenticated(authenticated bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.authenticated = authenticated
}

// ReadingCheck is what the one check of a copy found.
type ReadingCheck struct {
	Decode *blueprint.DecodeResult
	Status models.CheckStatus
	// ApplicationCounter and ApplicationKeyCheck are set for a payload carrying its own counter.
	ApplicationCounter  *uint32
	ApplicationKeyCheck []byte
}

// Check opens and decodes a copy the way Decode does without using any counter, and says whether it is signed and the signature holds.
func (s *DecoderService) Check(
	ctx context.Context, bp *models.Blueprint, userData []byte, formatID uint8,
	calibration map[string]interface{}, uplink *blueprint.Uplink,
) (*ReadingCheck, error) {
	probe := &checkProbe{}
	result, err := s.Decode(context.WithValue(ctx, probeKey{}, probe), bp, userData, formatID, calibration, uplink)
	if err != nil {
		return nil, err
	}
	check := &ReadingCheck{Decode: result, Status: probe.status(result)}
	if probe.counter != nil {
		check.ApplicationCounter, check.ApplicationKeyCheck = &probe.counter.Counter, probe.counter.KeyCheck
	}
	return check, nil
}

// status judges the signature: refused is invalid, verified is valid, protected but unverifiable is unreadable, anything else unsigned.
func (p *checkProbe) status(result *blueprint.DecodeResult) models.CheckStatus {
	switch {
	case result != nil && result.ErrorCode == blueprint.ErrApplicationSignatureMismatch:
		return models.CheckInvalidSignature
	case p.verified && p.authenticated:
		return models.CheckValidSignature
	case p.authenticated:
		return models.CheckUnreadable
	}
	return models.CheckUnsigned
}
