package models

// CounterDirection is the direction an application packet counter numbers.
type CounterDirection string

// Counter directions (CHECK constraint, migration 208).
const (
	CounterDownlink CounterDirection = "downlink"
)

// KeyCounterStatus tells whether the next number under a key can be given out.
type KeyCounterStatus string

// Counter states (CHECK constraint, migration 208).
const (
	KeyCounterOpen      KeyCounterStatus = "open"
	KeyCounterUnproven  KeyCounterStatus = "unproven"
	KeyCounterExhausted KeyCounterStatus = "exhausted"
)

// MaxApplicationCounter is the last packet counter number; it never wraps (AL 1.1.0 §3.5).
const MaxApplicationCounter = 1<<32 - 1

// KeyFingerprint is the keyed hash that names an endpoint's application key in stored state.
type KeyFingerprint []byte

// CommandSource is who protects the commands of an endpoint under one application key.
type CommandSource struct {
	EndpointID     int64          `db:"endpoint_id"`
	TenantID       int64          `db:"tenant_id"`
	KeyFingerprint KeyFingerprint `db:"key_fingerprint"`
	Type           SourceType     `db:"source_type"`
	// ACEUI names the application center; nil when KiloCenter protects the commands.
	ACEUI []byte `db:"ac_eui"`
	// Revision rises whenever the source changes.
	Revision int64 `db:"revision"`
}

// CommandSourceDecision is what an administrator decided about who protects the commands of an endpoint's key.
type CommandSourceDecision struct {
	TenantID   int64
	EndpointID int64
	Type       SourceType
	// ACEUI names the application center; nil when KiloCenter protects the commands.
	ACEUI []byte
	// LastUsedNumber is the last downlink counter number the key's other party used; nil when it is not known.
	LastUsedNumber *uint32
}
