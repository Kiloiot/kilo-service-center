// Package activation moves endpoints, one at a time and only after an
// administrator approved it, to the new rules for keys, attachments,
// receptions and downlinks.
package activation

import (
	"slices"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/blueprint"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

// Finding is one thing an administrator needs to know before the switch.
type Finding struct {
	Code     string
	Message  string
	Blocking bool
	// BaseStations are the stations the finding waits for.
	BaseStations []models.EUI
}

// Facts are what is known about an endpoint before it moves.
type Facts struct {
	Endpoint *models.EndPoint
	// Definition is the payload definition in use; nil when there is none.
	Definition *blueprint.Spec
	// UnprotectedPolicy is the approved answer for unprotected data; nil before one.
	UnprotectedPolicy *models.UnprotectedPolicy
	// UndecidedSource is true when an application center queued commands for the endpoint and nobody decided who protects them.
	UndecidedSource bool
	// CommandsSent is true when a command of this company was handed to a base station under the application key it has now.
	CommandsSent bool
	// PacketNumberUnproven is true when no signature of this session vouches for the highest packet number heard.
	PacketNumberUnproven bool
}

// check is one registered finding about an endpoint's registration and definition.
type check struct {
	finding Finding
	applies func(Facts) bool
}

// checks lists every finding about the registration and the definition; the
// device report and the approval read the same list.
var checks = []check{
	{Finding{Code: codeSendOnlyWithoutPermanentKey, Message: msgSendOnlyWithoutPermanentKey, Blocking: true},
		func(f Facts) bool { return !f.Endpoint.Bidi && !f.Endpoint.PreAttach }},
	{Finding{Code: codeRollingKeyWithoutJoin, Message: msgRollingKeyWithoutJoin, Blocking: true},
		func(f Facts) bool { return f.Endpoint.PreAttach && slices.ContainsFunc(f.modes(), rolling) }},
	{Finding{Code: codeRollingAndFixedKey, Message: msgRollingAndFixedKey, Blocking: true},
		func(f Facts) bool { return f.Definition != nil && f.Definition.KeyUse().Mixed() }},
	{Finding{Code: codeUnprotectedFormat, Message: msgUnprotectedFormat, Blocking: true},
		func(f Facts) bool { return f.UnprotectedPolicy == nil && f.sendsUnprotected() }},
	{Finding{Code: codeUnprotectedApproved, Message: msgUnprotectedApproved, Blocking: false},
		func(f Facts) bool { return f.UnprotectedPolicy != nil && f.sendsUnprotected() }},
	{Finding{Code: codeNoApplicationKey, Message: msgNoApplicationKey, Blocking: false},
		func(f Facts) bool {
			return f.Endpoint.ApplicationKeyStatus != models.ApplicationKeyReady && slices.ContainsFunc(f.modes(), encrypted)
		}},
	{Finding{Code: codeNoDefinition, Message: msgNoDefinition, Blocking: false}, func(f Facts) bool { return f.Definition == nil }},
	{Finding{Code: codePermanentNetworkKey, Message: msgPermanentNetworkKey, Blocking: false}, func(f Facts) bool { return f.Endpoint.PreAttach }},
	{Finding{Code: codeCommandNumbersUnknown, Message: msgCommandNumbersUnknown, Blocking: false},
		func(f Facts) bool { return f.CommandsSent && slices.ContainsFunc(f.commandModes(), ownCounter) }},
	{Finding{Code: codePacketNumberUnproven, Message: msgPacketNumberUnproven, Blocking: false}, func(f Facts) bool { return f.PacketNumberUnproven }},
	{Finding{Code: codeCommandsWithoutSource, Message: msgCommandsWithoutSource, Blocking: false}, func(f Facts) bool { return f.UndecidedSource }},
}

// Assess returns what the registration and the definition of an endpoint say about the switch.
func Assess(facts Facts) []Finding {
	var findings []Finding
	for _, c := range checks {
		if c.applies(facts) {
			findings = append(findings, c.finding)
		}
	}
	return findings
}

// modes describes the cryptography of every format; one that cannot be read counts as none.
func (f Facts) modes() []blueprint.ModeDescription {
	if f.Definition == nil {
		return nil
	}
	var modes []blueprint.ModeDescription
	for _, format := range slices.Concat(f.Definition.Uplink, f.Definition.Downlink) {
		mode, err := format.CryptoMode()
		if err != nil {
			mode = blueprint.CryptoModeNone
		}
		modes = append(modes, mode.Describe())
	}
	return modes
}

// commandModes describes the cryptography of the formats that carry commands.
func (f Facts) commandModes() []blueprint.ModeDescription {
	if f.Definition == nil {
		return nil
	}
	var modes []blueprint.ModeDescription
	for _, format := range f.Definition.Downlink {
		if mode, err := format.CryptoMode(); err == nil {
			modes = append(modes, mode.Describe())
		}
	}
	return modes
}

// sendsUnprotected reports whether any data may be readable or forgeable on the
// way; without a definition nothing proves the opposite.
func (f Facts) sendsUnprotected() bool {
	modes := f.modes()
	return len(modes) == 0 || slices.ContainsFunc(modes, func(m blueprint.ModeDescription) bool { return !m.ProtectsSharedNetwork() })
}

func rolling(m blueprint.ModeDescription) bool    { return m.ForwardSecret }
func ownCounter(m blueprint.ModeDescription) bool { return m.Counter == blueprint.CounterApplication }
func encrypted(m blueprint.ModeDescription) bool  { return m.Encrypted }

// openWork translates the open work the store names.
func openWork(blockers []models.ActivationBlocker) []Finding {
	findings := make([]Finding, 0, len(blockers))
	for _, blocker := range blockers {
		findings = append(findings, Finding{Code: string(blocker), Message: openWorkMessages[blocker], Blocking: true})
	}
	return findings
}

func blocked(findings []Finding) bool {
	return slices.ContainsFunc(findings, func(f Finding) bool { return f.Blocking })
}
