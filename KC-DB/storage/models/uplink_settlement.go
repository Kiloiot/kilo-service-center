package models

import (
	"crypto/sha256"
	"encoding/json"
	"time"

	"github.com/google/uuid"

	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/mioty"
)

// ContentHash fingerprints what makes two copies one candidate: the format and the exact bytes.
func ContentHash(format *uint8, userData []byte) []byte {
	hasher := sha256.New()
	var formatByte byte
	if format != nil {
		formatByte = *format
	}
	hasher.Write([]byte{formatByte})
	hasher.Write(userData)
	return hasher.Sum(nil)
}

// Candidate is one stored copy with everything the decision and the reading need.
type Candidate struct {
	StoredCopy
	ProvenJoinID        *int64   `db:"proven_join_id"`
	UserData            []byte   `db:"user_data"`
	DecodeStatus        *string  `db:"decode_status"`
	DecodeErrorCode     *string  `db:"decode_error_code"`
	DecodedPayload      []byte   `db:"decoded_payload"`
	DecodedExact        *string  `db:"decoded_payload_exact"`
	ApplicationCounter  *int64   `db:"application_counter"`
	ApplicationKeyCheck []byte   `db:"application_key_check"`
	OpID                int64    `db:"op_id"`
	RxDuration          *int64   `db:"rx_duration"`
	SNR                 float64  `db:"snr"`
	RSSI                float64  `db:"rssi"`
	EqSNR               *float64 `db:"eq_snr"`
	Profile             *string  `db:"profile"`
	Mode                *string  `db:"mode"`
	Subpackets          []byte   `db:"subpackets"`
	DlRxSnr             *float64 `db:"dl_rx_snr"`
	DlRxRssi            *float64 `db:"dl_rx_rssi"`
	IsDlOpen            bool     `db:"is_dl_open"`
	IsResponseExp       bool     `db:"is_response_exp"`
	IsDlAck             bool     `db:"is_dl_ack"`
}

// SameContent reports a copy of the same candidate: equal format and exact bytes.
func (c *Candidate) SameContent(other *Candidate) bool {
	return string(c.ContentHash) == string(other.ContentHash)
}

// Reception is the radio data of the copy as one base station reception.
func (c *Candidate) Reception() mioty.BaseStationReception {
	reception := mioty.BaseStationReception{
		BsEui:      mioty.EUI64FromBytes(c.BsEUI),
		RxTime:     c.RxTime,
		RxDuration: c.RxDuration,
		Snr:        c.SNR,
		Rssi:       c.RSSI,
		EqSnr:      c.EqSNR,
		Profile:    c.Profile,
		Mode:       c.Mode,
		DlRxSnr:    c.DlRxSnr,
		DlRxRssi:   c.DlRxRssi,
	}
	if len(c.Subpackets) > 0 {
		var subpackets mioty.Subpackets
		if json.Unmarshal(c.Subpackets, &subpackets) == nil {
			reception.Subpackets = &subpackets
		}
	}
	return reception
}

// SettlementEndpoint is the device state read under the device lock.
type SettlementEndpoint struct {
	SetupNumber   int64 `db:"setup_number"`
	SessionNumber int64 `db:"session_number"`
	// UnprotectedPolicy is what the administrator approved for data without encryption and signature; empty when none.
	UnprotectedPolicy string `db:"unprotected_policy"`
}

// CounterUse is what a decision records for one counter.
type CounterUse struct {
	Kind     PacketCounterKind
	Counter  uint32
	KeyCheck []byte
}

// SettlementInput is everything the decision of one transmission looks at.
type SettlementInput struct {
	Transmission Transmission
	Candidates   []Candidate
	Endpoint     SettlementEndpoint
	Network      CounterState
	NetworkUsed  map[int64][]byte
	Applications []CounterState
	// Joins is where each join the copies prove stands, read under the endpoint lock.
	Joins map[int64]JoinStatus
	Now   time.Time
}

// SettlementPlan is the decision: what the reading is and what it uses up.
type SettlementPlan struct {
	Status TransmissionStatus
	// WinnerID is the candidate the reading is made of; zero when nothing was accepted.
	WinnerID int64
	// HasValues is false for a reading that carries no decoded values.
	HasValues bool
	// WithholdsData is true when the bytes of the copy must not leave the server: the reading keeps only the reason.
	WithholdsData bool
	// Reason is why the reading carries no values, or why nothing was accepted.
	Reason string
	// Withheld gives each dropped candidate its reason.
	Withheld map[int64]string
	// NumberReused marks a number an approved unprotected endpoint used again.
	NumberReused bool
	// Uses are the counters the decision records; none when nothing is used up.
	Uses []CounterUse
	// SignatureChecked and ValidSignature feed the signature facts of the endpoint.
	SignatureChecked bool
	ValidSignature   bool
	// Acknowledges is true when the reading acknowledges a command of the previous window.
	Acknowledges bool
	// CompletesJoinID is the reserved join the winning reading proves and the decision completes; zero for none.
	CompletesJoinID int64
	Channels        []DeliveryChannel
}

// Settlement decides one transmission.
type Settlement interface {
	Decide(in *SettlementInput) (*SettlementPlan, error)
}

// SettledTransmission is what the store reports once the decision is committed.
type SettledTransmission struct {
	Transmission Transmission
	Plan         SettlementPlan
	// Message is the stored reading; nil when nothing was accepted.
	Message *mioty.ULDataMessage
	// Acknowledged is the command the reading acknowledged, nil for none.
	Acknowledged *DownlinkAcknowledged
	// StationSessionID is the session of the station of the winning copy.
	StationSessionID int64
	ReadingID        uuid.UUID
	// JoinCompleted is set when the decision completed a join the reading proved.
	JoinCompleted *CompletedJoin
}

// CompletedJoin names the join a reading completed, for the announcements after the commit.
type CompletedJoin struct {
	AttachCnt uint32
	// BaseStationSessionID is the station session that answered the join.
	BaseStationSessionID int64
}

// DownlinkAcknowledged names the command a reading acknowledged.
type DownlinkAcknowledged struct {
	DownlinkID int64
	QueID      int64
	Window     uint32
}
