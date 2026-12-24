package models

import "time"

// JoinStatus is where a join stands: reserved for one station until it ends.
type JoinStatus string

// Join statuses.
const (
	JoinReserved  JoinStatus = "reserved"
	JoinCompleted JoinStatus = "completed"
	JoinCancelled JoinStatus = "cancelled"
	JoinReplaced  JoinStatus = "replaced"
)

// JoinReservation is a join an endpoint asks for through one base station session.
type JoinReservation struct {
	TenantID             int64
	EndpointID           int64
	AttachCnt            uint32
	BaseStationSessionID int64
	OperationID          int64
	SessionKey           []byte
	// AttachRecord is what the completion writes, opaque to storage.
	AttachRecord []byte
}

// PendingJoin is a join behind one base station session, from its answer to its end.
type PendingJoin struct {
	ID                   int64
	TenantID             int64
	EndpointID           int64
	SetupNumber          int64
	AttachCnt            uint32
	BaseStationSessionID int64
	OperationID          int64
	Status               JoinStatus
	// SessionKey is empty once the join ended.
	SessionKey   []byte
	AttachRecord []byte
	ReservedAt   time.Time
	EndedAt      *time.Time
}
