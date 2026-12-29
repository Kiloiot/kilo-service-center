package activation

import (
	"errors"

	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

// Finding codes.
const (
	codeSendOnlyWithoutPermanentKey = "send_only_without_permanent_key"
	codeRollingKeyWithoutJoin       = "rolling_key_without_join"
	codeRollingAndFixedKey          = "rolling_and_fixed_key"
	codeUnprotectedFormat           = "unprotected_format"
	codeUnprotectedApproved         = "unprotected_format_approved"
	codeNoApplicationKey            = "no_application_key"
	codeNoDefinition                = "no_definition"
	codePermanentNetworkKey         = "permanent_network_key"
	codeCommandsWithoutSource       = "commands_without_source"
	codeCommandNumbersUnknown       = "command_numbers_unknown"
	codePacketNumberUnproven        = "packet_number_unproven"
)

// Finding messages.
const (
	msgSendOnlyWithoutPermanentKey = "The endpoint only sends, so it cannot join over the air, but it is not marked as pre-attached"
	msgRollingKeyWithoutJoin       = "The definition uses a rolling application key, which needs an over-the-air join, but the endpoint is pre-attached"
	msgRollingAndFixedKey          = "The definition uses a rolling and a fixed application key at the same time"
	msgUnprotectedFormat           = "Some data has no encryption and signature; the approval must say whether it is delivered or withheld"
	msgUnprotectedApproved         = "Some data has no encryption and signature and is treated as approved"
	msgNoApplicationKey            = "The definition needs an application key and none is ready"
	msgNoDefinition                = "No payload definition is known"
	msgPermanentNetworkKey         = "The endpoint keeps one network key for its lifetime"
	msgCommandNumbersUnknown       = "Commands were sent to the endpoint before the switch, so the numbers they used are not known; name the last used number with SetCommandSource or set a new application key, otherwise its commands wait"
	msgPacketNumberUnproven        = "No signature proved the highest packet number heard; after the switch readings up to it are refused, so compare it with the endpoint's latest readings"
	msgCommandsWithoutSource       = "An application center sent commands to the endpoint and nobody decided who protects them; its commands will wait until it is decided"

	msgStationDownlink       = "A base station may still hold a downlink of the endpoint"
	msgOpenReading           = "A reading of the endpoint is still being collected"
	msgUnknownCounters       = "The endpoint was heard before and its packet counter is not known"
	msgUncertainTransmission = "A protected command was handed to a base station and its result is not settled"
	msgMissingJoin           = "The endpoint is served today without an over-the-air join; under the new rules it would fall silent until it joins. Let it join, or approve that it is pre-attached"
)

// openWorkMessages names every kind of open work of the store.
var openWorkMessages = map[models.ActivationBlocker]string{
	models.ActivationBlockedByStationDownlink:       msgStationDownlink,
	models.ActivationBlockedByOpenReading:           msgOpenReading,
	models.ActivationBlockedByUnknownCounters:       msgUnknownCounters,
	models.ActivationBlockedByUncertainTransmission: msgUncertainTransmission,
	models.ActivationBlockedByMissingJoin:           msgMissingJoin,
}

const (
	errWrapResolveDefinition = "resolve endpoint definition"
	errWrapParseDefinition   = "parse endpoint definition"
	errWrapReadCommandSource = "read whether commands wait for a source decision"
	errWrapReadSentCommands  = "read whether commands were sent before the switch"
	errWrapReadPacketNumber  = "read whether the highest packet number is proven"
	errWrapReadHolders       = "read which base stations hold commands"
)

var (
	// ErrBlocked refuses the approval of an endpoint whose registration or definition does not fit the new rules.
	ErrBlocked = errors.New("endpoint does not fit the new rules")

	errMissingDependency = errors.New("activation service needs a store, endpoints and definitions")
)
