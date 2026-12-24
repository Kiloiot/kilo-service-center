// Package protection is the one rule that decides whether data of an endpoint
// may be accepted from it or sent to it, by the cryptography mode of the
// format. Unknown, missing and invalid are never allowed.
package protection

import (
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/blueprint"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

// Direction is the way the data travels.
type Direction int

// Directions of data.
const (
	Uplink Direction = iota
	Downlink
)

// Facts is what the rule decides on.
type Facts struct {
	Direction Direction
	// Spec is the endpoint's definition; nil when it has none.
	Spec     *blueprint.Spec
	FormatID uint8
	// Policy is the owner's decision about unprotected data; nil when none was made.
	Policy *models.UnprotectedPolicy
	// Checked says the protection was proven for this data: the signature of an uplink verified, or for a
	// downlink a sealer, a ready key and a counter exist.
	Checked bool
}

// Verdict is the rule's answer.
type Verdict struct {
	Accepted bool
	// Reason says why data is withheld; empty when it is accepted.
	Reason models.HoldReason
	// Mode is the mode the format declares, when it could be resolved.
	Mode blueprint.CryptoMode
}

// Decide accepts data of a protecting mode only when the protection was checked, and data of any other mode
// only when the owner decided to deliver unprotected data.
func Decide(f Facts) Verdict {
	format, reason := lookup(f)
	if reason != "" {
		return Verdict{Reason: reason}
	}
	mode, err := format.CryptoMode()
	if err != nil {
		return Verdict{Reason: models.HoldInvalidMode}
	}
	return verdictOf(mode, Admit(mode.Describe().ProtectsSharedNetwork(), f.Checked, f.Policy))
}

// Admit is the whole decision for data once its mode is known: data of a protecting mode only when its protection
// was proven, any other data only when the owner decided to deliver unprotected data.
func Admit(protects, proven bool, policy *models.UnprotectedPolicy) bool {
	if protects {
		return proven
	}
	return policy != nil && *policy == models.UnprotectedDeliver
}

func verdictOf(mode blueprint.CryptoMode, accepted bool) Verdict {
	if accepted {
		return Verdict{Accepted: true, Mode: mode}
	}
	return Verdict{Reason: models.HoldProtectionWithheld, Mode: mode}
}

func lookup(f Facts) (*blueprint.PayloadFormat, models.HoldReason) {
	if f.Spec == nil {
		return nil, models.HoldNoDefinition
	}
	formats := f.Spec.Uplink
	if f.Direction == Downlink {
		formats = f.Spec.Downlink
	}
	for i := range formats {
		if formats[i].FormatID == f.FormatID {
			return &formats[i], ""
		}
	}
	return nil, models.HoldUnknownFormat
}

// State is what an endpoint's definition amounts to, for the endpoint's protection_state.
type State int

// Protection states of an endpoint; the order is the order of the API enumeration.
const (
	StateUnspecified State = iota
	StateProtected
	StateUnprotected
	StateWithheld
)

// Summarize judges every format of the definition as if its protection were checked: any format that would be
// withheld makes the endpoint withheld, any delivered unprotected one makes it unprotected.
func Summarize(spec *blueprint.Spec, policy *models.UnprotectedPolicy) State {
	if spec == nil || len(spec.Uplink)+len(spec.Downlink) == 0 {
		return StateUnspecified
	}
	state := StateProtected
	for _, dir := range []struct {
		direction Direction
		formats   []blueprint.PayloadFormat
	}{{Uplink, spec.Uplink}, {Downlink, spec.Downlink}} {
		for _, format := range dir.formats {
			verdict := Decide(Facts{Direction: dir.direction, Spec: spec, FormatID: format.FormatID, Policy: policy, Checked: true})
			switch {
			case !verdict.Accepted:
				return StateWithheld
			case !verdict.Mode.Describe().ProtectsSharedNetwork():
				state = StateUnprotected
			}
		}
	}
	return state
}
