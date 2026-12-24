package models

import "time"

// AttemptStatus is where one attempt to hand a command to a base station stands (CHECK constraint, migration 208).
type AttemptStatus string

// States the code compares; its queries also settle and burn attempts.
const (
	AttemptPrepared   AttemptStatus = "prepared"
	AttemptHandedOver AttemptStatus = "handed_over"
)

// DownlinkAttempt is one attempt to hand a command to a base station, with the exact bytes of that attempt.
type DownlinkAttempt struct {
	ID         int64 `db:"id"`
	TenantID   int64 `db:"tenant_id"`
	DownlinkID int64 `db:"downlink_id"`
	// Attempt counts the attempts of the command, from one.
	Attempt        int            `db:"attempt"`
	EndpointID     int64          `db:"endpoint_id"`
	SetupNumber    int64          `db:"setup_number"`
	SessionNumber  int64          `db:"session_number"`
	Format         int            `db:"format"`
	CryptoMode     int            `db:"crypto_mode"`
	KeyFingerprint KeyFingerprint `db:"key_fingerprint"`
	// CounterKind and Counter are empty for data that carries no packet counter.
	CounterKind    *PacketCounterKind `db:"counter_kind"`
	Counter        *int64             `db:"counter"`
	SourceRevision *int64             `db:"source_revision"`
	Payload        []byte             `db:"payload"`
	// LatestHandoverAt is the last moment the bytes can still reach the station for their window; nil for data not tied to one.
	LatestHandoverAt *time.Time    `db:"latest_handover_at"`
	BsEUI            []byte        `db:"bs_eui"`
	StationOperation *int64        `db:"station_operation"`
	Status           AttemptStatus `db:"status"`
	// The four facts of a transmission, each nil until known.
	StationAcceptedAt      *time.Time `db:"station_accepted_at"`
	RadioSentAt            *time.Time `db:"radio_sent_at"`
	EndpointAcknowledgedAt *time.Time `db:"endpoint_acknowledged_at"`
	ExecutedAt             *time.Time `db:"executed_at"`
	CreatedAt              time.Time  `db:"created_at"`
}

// Open reports whether the attempt may still reach, or may already be at, a base station.
func (a *DownlinkAttempt) Open() bool {
	return a.Status == AttemptPrepared || a.Status == AttemptHandedOver
}

// ResumedDownlink names a stored dlDataQue a resumed station session is about to be sent again. Operation IDs
// start again with every new session, so the queue ID says which command it carries.
type ResumedDownlink struct {
	TenantID         int64
	QueID            int64
	OperationID      int64
	BsEUI            []byte
	StationSessionID int64
}
