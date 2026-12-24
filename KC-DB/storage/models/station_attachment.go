package models

import "time"

// AttachmentDecision is what a base station confirmed about an endpoint.
type AttachmentDecision string

// Decisions a base station can confirm (CHECK constraint, migration 206).
const (
	DecisionAttached AttachmentDecision = "attached"
	DecisionDetached AttachmentDecision = "detached"
)

// StationAttachment is the attach or detach decision a base station session confirmed for an endpoint:
// the decision time, setup and session the confirmed propagate carried.
type StationAttachment struct {
	BaseStationSessionID int64              `db:"basestation_session_id"`
	TenantID             int64              `db:"tenant_id"`
	EUI                  EUI                `db:"ep_eui"`
	EndpointID           *int64             `db:"endpoint_id"`
	Decision             AttachmentDecision `db:"decision"`
	DecidedAt            *time.Time         `db:"decided_at"`
	SetupNumber          int64              `db:"setup_number"`
	SessionNumber        int64              `db:"session_number"`
	ConfirmedAt          time.Time          `db:"confirmed_at"`
}

// Holds reports whether the attachment is the decision the endpoint holds now: attached, at the same
// decision time, in the same setup and session.
func (a StationAttachment) Holds(endpoint *EndPoint) bool {
	return a.Decision == DecisionAttached && a.EndpointID != nil && *a.EndpointID == endpoint.ID && a.SameDecisionAs(endpoint)
}

// SameDecisionAs reports whether the attachment was made at the endpoint's present decision time, setup and session.
func (a StationAttachment) SameDecisionAs(endpoint *EndPoint) bool {
	sameTime := (a.DecidedAt == nil && endpoint.AttachmentChangedAt == nil) ||
		(a.DecidedAt != nil && endpoint.AttachmentChangedAt != nil && a.DecidedAt.Equal(*endpoint.AttachmentChangedAt))
	return sameTime && a.SetupNumber == endpoint.SetupNumber && a.SessionNumber == endpoint.SessionNumber
}

// StationConfirmation is a station's answer to the propagate of one endpoint decision; it counts only
// while the endpoint still holds exactly that decision.
type StationConfirmation struct {
	BaseStationSessionID int64
	TenantID             int64
	EndpointID           int64
	Decision             AttachmentDecision
	DecidedAt            *time.Time
	SetupNumber          int64
	SessionNumber        int64
}

// NetworkKeyScope says which base stations are given the permanent network key of a pre-attached endpoint.
type NetworkKeyScope string

// Scopes of the permanent network key (protocol.permanent_network_key_scope).
const (
	NetworkKeyAllStations   NetworkKeyScope = "all_stations"
	NetworkKeyOwnerStations NetworkKeyScope = "owner_stations"
)

// Valid reports whether the scope is one of the named ones.
func (s NetworkKeyScope) Valid() bool {
	return s == NetworkKeyAllStations || s == NetworkKeyOwnerStations
}

// Reaches reports whether a station of stationTenantID is given the permanent key of an endpoint owned by ownerTenantID.
func (s NetworkKeyScope) Reaches(stationTenantID, ownerTenantID int64) bool {
	return s != NetworkKeyOwnerStations || stationTenantID == ownerTenantID
}

// RemovedStationEndpoint is an endpoint that was removed while a base station still held it.
type RemovedStationEndpoint struct {
	EUI      EUI   `db:"ep_eui"`
	TenantID int64 `db:"tenant_id"`
}

// StationMayHold is an attach a base station session took although the decision no longer stands: the
// station may hold the key, so a detach has to follow. EndpointID is zero for an endpoint that is gone.
type StationMayHold struct {
	BaseStationSessionID int64
	EUI                  EUI
	TenantID             int64
	EndpointID           int64
	DecidedAt            *time.Time
	SetupNumber          int64
	SessionNumber        int64
}
