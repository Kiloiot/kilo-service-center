package models

import (
	"time"

	"github.com/google/uuid"

	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/mioty"
)

// TransmissionStatus is where one radio transmission stands (CHECK constraint, migration 204).
type TransmissionStatus string

// States of a transmission record.
const (
	TransmissionOpen       TransmissionStatus = "open"
	TransmissionSettled    TransmissionStatus = "settled"
	TransmissionUnresolved TransmissionStatus = "unresolved"
)

// CheckStatus is what the one check on arrival found about a copy (CHECK constraint, migration 204).
type CheckStatus string

// Results of the check of a copy.
const (
	CheckValidSignature   CheckStatus = "valid_signature"
	CheckUnsigned         CheckStatus = "unsigned"
	CheckInvalidSignature CheckStatus = "invalid_signature"
	CheckUnreadable       CheckStatus = "unreadable"
)

// CounterHistory tells what is known about the numbers an endpoint used before its counters were kept here.
type CounterHistory string

// Histories at the switch to the new rules (CHECK constraint, migration 204).
const (
	CounterHistoryEmpty   CounterHistory = "empty"
	CounterHistoryKnown   CounterHistory = "known"
	CounterHistoryUnknown CounterHistory = "unknown"
)

// CounterBlockBits is how many numbers one used_packet_counters row covers.
const CounterBlockBits = 1024

// TransmissionKey names one transmission of one registration, setup and session.
type TransmissionKey struct {
	TenantID      int64
	EndpointID    int64
	SetupNumber   int64
	SessionNumber int64
	PacketCnt     uint32
}

// Transmission is one record per radio transmission.
type Transmission struct {
	ID        int64     `db:"id"`
	ReadingID uuid.UUID `db:"reading_id"`
	TenantID  int64     `db:"tenant_id"`
	// EndpointID is zero once the endpoint was removed.
	EndpointID     int64              `db:"endpoint_id"`
	EpEUI          EUI                `db:"ep_eui"`
	SetupNumber    int64              `db:"setup_number"`
	SessionNumber  int64              `db:"session_number"`
	PacketCnt      int64              `db:"packet_cnt"`
	FirstArrivalAt time.Time          `db:"first_arrival_at"`
	DecideAt       time.Time          `db:"decide_at"`
	OrgUUID        *uuid.UUID         `db:"org_uuid"`
	Status         TransmissionStatus `db:"status"`
	SettledAt      *time.Time         `db:"settled_at"`
	IsAccepted     bool               `db:"is_accepted"`
}

// EndpointRemoved reports whether the endpoint was removed after the transmission arrived.
func (t *Transmission) EndpointRemoved() bool { return t.EndpointID == 0 }

// UplinkCopy is one reception of a transmission with what the check on arrival found.
type UplinkCopy struct {
	Key TransmissionKey
	// Message holds the exact bytes, radio data and flags of the reception; its ID is not used.
	Message          *mioty.ULDataMessage
	StationSessionID int64
	IsOwnStation     bool
	Check            CheckStatus
	WithheldReason   string
	// DecodedExact is the decoded JSON text when it holds a zero character jsonb cannot store.
	DecodedExact string
	// ApplicationCounter is the counter of the application layer the copy carried, when its mode has one.
	ApplicationCounter *uint32
	// OrgUUID is the owner organization at the first arrival; nil when it could not be resolved.
	OrgUUID *uuid.UUID
	// ApplicationKeyCheck identifies the application key the application counter counts under.
	ApplicationKeyCheck []byte
	// ProvenJoinID is the reserved join under which the copy's signature held; nil when it held under the present session.
	ProvenJoinID *int64
}

// StoredCopy is a copy as the matcher and the decision see it.
type StoredCopy struct {
	ID               int64       `db:"id"`
	TransmissionID   int64       `db:"transmission_id"`
	ContentHash      []byte      `db:"content_hash"`
	Format           *int16      `db:"format"`
	CheckStatus      CheckStatus `db:"check_status"`
	WithheldReason   *string     `db:"withheld_reason"`
	IsWinner         bool        `db:"is_winner"`
	IsOwnStation     bool        `db:"is_own_station"`
	StationSessionID *int64      `db:"station_session_id"`
	BsEUI            []byte      `db:"bs_eui"`
	RxTime           int64       `db:"rx_time"`
	ArrivedAt        time.Time   `db:"arrived_at"`
}

// ArrivalKind is what the matching order made of a copy.
type ArrivalKind int

// Outcomes of matching a copy on arrival.
const (
	// ArrivalNew starts a transmission record.
	ArrivalNew ArrivalKind = iota
	// ArrivalRetry is the same station operation again; it gets the stored answer.
	ArrivalRetry
	// ArrivalJoined is a copy of an open transmission.
	ArrivalJoined
	// ArrivalRepeat is the same station at another radio time: a transmission of its own with the same number.
	ArrivalRepeat
	// ArrivalLate is one more reception of a decided reading.
	ArrivalLate
	// ArrivalRecheck is a copy checked with another definition than the open transmission it belongs to is pinned to: nothing is stored, the copy is to be checked again with ArrivalResult.Pinned.
	ArrivalRecheck
	// ArrivalDiagnostic is a different copy after the decision, linked to it and used for nothing.
	ArrivalDiagnostic
)

// ArrivalContext is what the matching order looks at.
type ArrivalContext struct {
	StationSessionID int64
	OpID             int64
	BsEUI            []byte
	RxTime           int64
	ContentHash      []byte
	Format           *int16
	Now              time.Time
	// Answer is the reading the station was already told about for this operation, nil for none.
	Answer *StationAnswer
	// Transmissions are the records of the same number, oldest first.
	Transmissions []StoredTransmission
}

// StoredTransmission is a transmission record with its copies.
type StoredTransmission struct {
	Transmission
	Copies []StoredCopy
}

// StationAnswer is the answer a station got for an operation.
type StationAnswer struct {
	StationSessionID int64     `db:"station_session_id"`
	OpID             int64     `db:"op_id"`
	TenantID         int64     `db:"tenant_id"`
	ReadingID        uuid.UUID `db:"reading_id"`
	AnsweredAt       time.Time `db:"answered_at"`
}

// ArrivalMatch is the verdict of the matching order.
type ArrivalMatch struct {
	Kind ArrivalKind
	// Transmission is the record the copy joins; nil for ArrivalNew and ArrivalRepeat.
	Transmission *StoredTransmission
	// ReadingID is the answer of a retry.
	ReadingID uuid.UUID
}

// ArrivalMatcher applies the matching order to a copy.
type ArrivalMatcher interface {
	Match(ctx *ArrivalContext) ArrivalMatch
}

// ArrivalResult is what storing a copy returns to the station's handler.
type ArrivalResult struct {
	Kind ArrivalKind
	// Pinned is the definition to check the copy with again; set for ArrivalRecheck.
	Pinned         *DefinitionSnapshot
	ReadingID      uuid.UUID
	TransmissionID int64
	DecideAt       time.Time
}

// CounterState is what one counter of one setup and session knows.
type CounterState struct {
	TenantID           int64             `db:"tenant_id"`
	EndpointID         int64             `db:"endpoint_id"`
	Kind               PacketCounterKind `db:"counter_kind"`
	SetupNumber        int64             `db:"setup_number"`
	SessionNumber      int64             `db:"session_number"`
	KeyCheck           []byte            `db:"key_check"`
	History            CounterHistory    `db:"history_status"`
	Highest            *int64            `db:"highest_counter"`
	Floor              *int64            `db:"floor_counter"`
	SignatureCheckedAt *time.Time        `db:"signature_checked_at"`
	ValidSignatureAt   *time.Time        `db:"valid_signature_at"`
	UpdatedAt          time.Time         `db:"updated_at"`
}

// DecidedTransmissionRetention is how long a decided transmission and its copies are kept.
const DecidedTransmissionRetention = 30 * 24 * time.Hour

// KeptAcknowledgmentRetention is how long after its decision a reading's kept acknowledgment still waits for the command's result.
const KeptAcknowledgmentRetention = time.Hour

// KeptAcknowledgmentBatch is how many kept acknowledgments one sweep matches.
const KeptAcknowledgmentBatch = 100

// DecidedCleanupBatch is how many decided transmissions one cleanup step removes.
const DecidedCleanupBatch = 500
