package models

import (
	"bytes"
	"time"
)

// ApplicationKeyStatus tells whether an endpoint's application key can be used.
type ApplicationKeyStatus string

// Application key states (CHECK constraint, migration 202).
const (
	ApplicationKeyNotSet      ApplicationKeyStatus = "not_set"
	ApplicationKeyReady       ApplicationKeyStatus = "ready"
	ApplicationKeyNeedsNewKey ApplicationKeyStatus = "needs_new_key"
)

// RulesStatus is the set of rules an endpoint follows for its keys,
// attachments, receptions and downlinks.
type RulesStatus string

// Rules an endpoint can follow (CHECK constraint, migration 202).
const (
	RulesPrevious RulesStatus = "previous"
	RulesDraining RulesStatus = "draining"
	RulesActive   RulesStatus = "active"
)

// New reports whether the endpoint follows the new rules; a draining one still follows the previous ones.
func (s RulesStatus) New() bool { return s == RulesActive }

// HoldsDownlinks reports whether no downlink of the endpoint may leave for a base station.
func (s RulesStatus) HoldsDownlinks() bool { return s == RulesDraining }

// HoldsSetup reports whether the endpoint's keys and way of attaching may not change.
func (s RulesStatus) HoldsSetup() bool { return s == RulesDraining }

// ByRules is one behavior in both sets of rules.
type ByRules[T any] struct {
	Previous T
	Active   T
}

// For returns the implementation an endpoint with the given status follows.
func (b ByRules[T]) For(status RulesStatus) T {
	if status.New() {
		return b.Active
	}
	return b.Previous
}

// KeyEdit is what a save does to a stored key.
type KeyEdit int

// Edits of a stored key.
const (
	KeyKept KeyEdit = iota
	KeyReplaced
	KeyCleared
	// KeyAlreadyHeld is a typed key the endpoint already holds or has used; it changes nothing.
	KeyAlreadyHeld
)

// KeyOutcome is what a save did to a key.
type KeyOutcome int

// Outcomes of a key a save named.
const (
	KeyNotNamed KeyOutcome = iota
	KeySaved
	KeyUnchanged
	KeyRemoved
)

// EndpointSetup is the locked state of an endpoint a change is decided on.
type EndpointSetup struct {
	EndpointID            int64                `db:"id"`
	TenantID              int64                `db:"tenant_id"`
	OwnerTenantID         int64                `db:"owner_tenant_id"`
	EUI                   EUI                  `db:"ep_eui"`
	PreAttach             bool                 `db:"pre_attach"`
	Bidi                  bool                 `db:"bidi"`
	NwkSnKey              []byte               `db:"nwk_key"`
	AppKey                []byte               `db:"app_key"`
	SetupNumber           int64                `db:"setup_number"`
	SessionNumber         int64                `db:"session_number"`
	ApplicationKeyStatus  ApplicationKeyStatus `db:"application_key_status"`
	RulesStatus           RulesStatus          `db:"rules_status"`
	SessionFirstReadingAt *time.Time           `db:"session_first_reading_at"`
	HasSession            bool                 `db:"has_session"`
	NwkSnKeyOutcome       KeyOutcome           `db:"-"`
	AppKeyOutcome         KeyOutcome           `db:"-"`
}

// ActivationApproval is what an administrator approved before an endpoint moves to the new rules.
type ActivationApproval struct {
	EndpointID    int64 `db:"endpoint_id"`
	TenantID      int64 `db:"tenant_id"`
	SetupNumber   int64 `db:"setup_number"`
	SessionNumber int64 `db:"session_number"`
	// CorrectedPreAttach is the pre_attach value the activation writes; nil when the stored one is right.
	CorrectedPreAttach *bool `db:"corrected_pre_attach"`
	// UnprotectedPolicy decides about data without encryption and signature; nil when the endpoint sends none.
	UnprotectedPolicy *UnprotectedPolicy `db:"unprotected_policy"`
	ApprovedBy        string             `db:"approved_by"`
	ApprovedAt        time.Time          `db:"approved_at"`
	ActivatedAt       *time.Time         `db:"activated_at"`
}

// UnprotectedPolicy is what happens to an endpoint's data without encryption and signature.
type UnprotectedPolicy string

// Policies for unprotected data (CHECK constraint, migration 202).
const (
	UnprotectedDeliver  UnprotectedPolicy = "deliver"
	UnprotectedWithhold UnprotectedPolicy = "withhold"
)

// ActivationBlocker names one kind of open work, or one missing fact, that keeps an endpoint from the new rules.
type ActivationBlocker string

// Open work that keeps an endpoint from the new rules.
const (
	// ActivationBlockedByStationDownlink is a downlink a base station may hold or whose result is unknown.
	ActivationBlockedByStationDownlink ActivationBlocker = "station_downlink"
	// ActivationBlockedByOpenReading is a transmission whose reading is still being collected.
	ActivationBlockedByOpenReading ActivationBlocker = "open_reading"
	// ActivationBlockedByUnknownCounters is an endpoint heard before whose packet counter is not known.
	ActivationBlockedByUnknownCounters ActivationBlocker = "unknown_counters"
	// ActivationBlockedByUncertainTransmission is a protected command handed to a station whose result is not settled.
	ActivationBlockedByUncertainTransmission ActivationBlocker = "uncertain_transmission"
	// ActivationBlockedByMissingJoin is an attached endpoint the new rules would stop serving: it joins over the air and has no joined session.
	ActivationBlockedByMissingJoin ActivationBlocker = "missing_join"
)

// EndpointSetupEdit is what a save asks of an endpoint's setup.
type EndpointSetupEdit struct {
	// EUI replaces the stored one; the zero EUI keeps it.
	EUI          EUI
	PreAttach    bool
	Bidi         bool
	NwkSnKey     []byte
	NwkSnKeyEdit KeyEdit
	AppKey       []byte
	AppKeyEdit   KeyEdit
	// AppKeyCheck identifies the typed application key; nil when none is typed.
	AppKeyCheck []byte
}

// With returns the setup after edit, one setup number later when a key, the
// EUI or the way of attaching really changes.
func (s *EndpointSetup) With(edit EndpointSetupEdit) *EndpointSetup {
	next := *s
	if edit.EUI != (EUI{}) {
		next.EUI = edit.EUI
	}
	next.PreAttach, next.Bidi = edit.PreAttach, edit.Bidi
	next.NwkSnKey, next.NwkSnKeyOutcome = edit.NwkSnKeyEdit.apply(s.NwkSnKey, edit.NwkSnKey)
	next.AppKey, next.AppKeyOutcome = edit.AppKeyEdit.apply(s.AppKey, edit.AppKey)

	appKeyChanged := !bytes.Equal(next.AppKey, s.AppKey)
	switch {
	case edit.AppKeyEdit == KeyCleared:
		appKeyChanged = s.ApplicationKeyStatus != ApplicationKeyNotSet
		next.ApplicationKeyStatus = ApplicationKeyNotSet
	case appKeyChanged:
		next.ApplicationKeyStatus = ApplicationKeyReady
	}
	if appKeyChanged || !bytes.Equal(next.NwkSnKey, s.NwkSnKey) ||
		next.EUI != s.EUI || next.PreAttach != s.PreAttach || next.Bidi != s.Bidi {
		next.SetupNumber++
	}
	return &next
}

func (e KeyEdit) apply(stored, edited []byte) ([]byte, KeyOutcome) {
	switch {
	case e == KeyAlreadyHeld:
		return stored, KeyUnchanged
	case e == KeyReplaced && bytes.Equal(stored, edited):
		return stored, KeyUnchanged
	case e == KeyReplaced:
		return edited, KeySaved
	case e == KeyCleared:
		return nil, KeyRemoved
	default:
		return stored, KeyNotNamed
	}
}
