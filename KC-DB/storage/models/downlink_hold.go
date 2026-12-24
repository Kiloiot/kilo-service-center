package models

// HoldReason is why a pending downlink waits; the visible reason of the API and the page.
type HoldReason string

// Hold reasons (CHECK constraint on downlink_queue.hold_reason, migration 208).
const (
	HoldDraining           HoldReason = "draining"
	HoldNoDefinition       HoldReason = "no_definition"
	HoldUnknownFormat      HoldReason = "unknown_format"
	HoldInvalidMode        HoldReason = "invalid_mode"
	HoldProtectionWithheld HoldReason = "protection_withheld"
	HoldSourceUnverified   HoldReason = "source_unverified"
	HoldSourceChanged      HoldReason = "source_changed"
	HoldCounterUnproven    HoldReason = "counter_unproven"
	HoldNeedsNewKey        HoldReason = "needs_new_key"
	HoldKeyNotReady        HoldReason = "key_not_ready"
	HoldWindowNotProvable  HoldReason = "window_not_provable"
	HoldSizeExceeded       HoldReason = "size_exceeded"
	HoldStationUnclear     HoldReason = "station_unclear"
	HoldCounterBound       HoldReason = "counter_bound"
)

// EndpointWide reports whether the reason holds for every command of the endpoint, so the commands behind a held one
// wait for the same reason; every other reason belongs to the one command.
func (r HoldReason) EndpointWide() bool {
	switch r {
	case HoldDraining, HoldNeedsNewKey, HoldKeyNotReady, HoldWindowNotProvable, HoldStationUnclear, HoldCounterUnproven:
		return true
	}
	return false
}

// SourceType is who protects the commands of an endpoint.
type SourceType string

// Command sources (CHECK constraint, migration 208).
const (
	SourceKiloCenter        SourceType = "kilocenter"
	SourceApplicationCenter SourceType = "application_center"
)
