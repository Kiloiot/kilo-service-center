// Package blueprint provides centralized error tokens for blueprint operations.
// All blueprint decode errors should use these tokens for consistent messaging
// and error tracking. Frontend display strings are in KC-Web messages.ts.
package blueprint

import (
	"errors"
	"fmt"
)

// Error tokens for blueprint operations (centralized, no inline strings)
// These tokens map to human-readable messages via ResolveErrorMessage().
const (
	// Validation errors
	ErrInvalidBlueprintJSON = "blueprint.error.invalid_json"
	ErrMissingVersion       = "blueprint.error.missing_version"
	ErrMissingTypeEUI       = "blueprint.error.missing_type_eui"
	ErrInvalidTypeEUILength = "blueprint.error.invalid_type_eui_length"
	ErrInvalidTypeEUIFormat = "blueprint.error.invalid_type_eui_format"
	ErrMissingUplinkDefs    = "blueprint.error.missing_uplink_definitions"
	ErrInvalidSpecVersion   = "blueprint.error.invalid_spec_version"
	ErrDuplicateFormatID    = "blueprint.error.duplicate_format_id"
	ErrMissingFormatID      = "blueprint.error.missing_format_id"
	ErrInvalidCryptoMode    = "blueprint.error.invalid_crypto_mode"
	ErrBlueprintTooLarge    = "blueprint.error.too_large"
	ErrPayloadReadLimit     = "blueprint.error.payload_read_limit"
	ErrExpressionsTooLong   = "blueprint.error.expressions_too_long"

	ErrInvalidComponentName   = "blueprint.error.invalid_component_name"
	ErrDuplicateComponentName = "blueprint.error.duplicate_component_name"

	// Decode errors
	ErrFormatIDNotFound     = "blueprint.error.format_id_not_found"
	ErrPayloadTooShort      = "blueprint.error.payload_too_short"
	ErrPayloadSizeMismatch  = "blueprint.error.payload_size_mismatch"
	ErrInvalidExpression    = "blueprint.error.invalid_expression"
	ErrTypeConversionFailed = "blueprint.error.type_conversion_failed"
	ErrExpressionEvalFailed = "blueprint.error.expression_eval_failed"
	ErrCalibrationNotFound  = "blueprint.error.calibration_not_found"
	ErrInvalidFieldType     = "blueprint.error.invalid_field_type"
	ErrInvalidBitOffset     = "blueprint.error.invalid_bit_offset"
	ErrInvalidBitSize       = "blueprint.error.invalid_bit_size"
	ErrOverflowDetected     = "blueprint.error.overflow_detected"
	ErrEnumValueNotMapped   = "blueprint.error.enum_value_not_mapped"

	// Application layer cryptography errors (AL 1.1.0 §3)
	ErrApplicationKeyMissing        = "blueprint.error.application_key_missing"
	ErrAttachmentNonceMismatch      = "blueprint.error.attachment_nonce_mismatch"
	ErrForwardSecrecyNeedsAttach    = "blueprint.error.forward_secrecy_requires_attach"
	ErrSessionKeyUnreachable        = "blueprint.error.session_key_unreachable"
	ErrApplicationSignatureMismatch = "blueprint.error.application_signature_mismatch"
	ErrApplicationCounterReplayed   = "blueprint.error.application_counter_not_advanced"
	ErrNetworkCounterReused         = "blueprint.error.network_counter_reused"

	// Component resolution errors
	ErrComponentRefNotFound = "blueprint.error.component_ref_not_found"

	// Internal errors
	ErrInternalDecodePanic    = "blueprint.error.internal_decode_panic"
	ErrInternalParseError     = "blueprint.error.internal_parse_error"
	ErrInvalidCryptoFieldType = "blueprint.error.invalid_crypto_field_type"

	// Naming and registry-path validation.
	ErrInvalidRegistryPathSegment = "blueprint.error.invalid_registry_path_segment"
	ErrInvalidModelCode           = "blueprint.error.invalid_model_code"
)

// errorMessages maps error tokens to human-readable messages.
// These messages are for logging and internal diagnostics only.
// User-facing messages are defined in KC-Web messages.ts.
var errorMessages = map[string]string{
	// Validation errors
	ErrInvalidBlueprintJSON: "Blueprint JSON is invalid or malformed",
	ErrMissingVersion:       "Blueprint is missing required 'version' field",
	ErrMissingTypeEUI:       "Blueprint is missing required 'typeEui' field",
	ErrInvalidTypeEUILength: "Type EUI must be exactly 8 bytes",
	ErrInvalidTypeEUIFormat: "Type EUI must be 16 hexadecimal characters",
	ErrMissingUplinkDefs:    "Blueprint must have at least one uplink definition",
	ErrInvalidSpecVersion:   "Blueprint specification version is not supported",
	ErrDuplicateFormatID:    "Duplicate format ID found in blueprint definitions",
	ErrMissingFormatID:      "Payload format is missing required 'id' field",
	ErrInvalidCryptoMode:    "Crypto mode is not one of the application layer modes",
	ErrBlueprintTooLarge:    "Blueprint is too large",
	ErrPayloadReadLimit:     "Components read the same payload bits too many times",
	ErrExpressionsTooLong:   "Functions and conditions of a payload format are too long in total",

	ErrInvalidComponentName:   "Component name must start with a letter and contain only letters, digits and underscores",
	ErrDuplicateComponentName: "Component name is used more than once in a payload format",

	// Decode errors
	ErrFormatIDNotFound:     "No payload format found for the given format ID",
	ErrPayloadTooShort:      "Payload is too short for the blueprint definition",
	ErrPayloadSizeMismatch:  "Payload size does not match the blueprint definition",
	ErrInvalidExpression:    "Expression in the blueprint is invalid",
	ErrTypeConversionFailed: "Failed to convert extracted value to target type",
	ErrExpressionEvalFailed: "Failed to evaluate func expression",
	ErrCalibrationNotFound:  "Referenced calibration key not found in endpoint data",
	ErrInvalidFieldType:     "Unknown or unsupported field type in blueprint",
	ErrInvalidBitOffset:     "Bit offset is invalid or out of range",
	ErrInvalidBitSize:       "Bit size is invalid or exceeds payload bounds",
	ErrOverflowDetected:     "Numeric overflow detected during decoding",
	ErrEnumValueNotMapped:   "Enum value not found in mapping",

	// Application layer cryptography errors
	ErrApplicationKeyMissing:        "No application key to decode the protected payload",
	ErrAttachmentNonceMismatch:      "Attachment nonce was not signed with the application key",
	ErrForwardSecrecyNeedsAttach:    "Forward secrecy needs an over-the-air attachment",
	ErrSessionKeyUnreachable:        "Application session key cannot be derived for this attach counter",
	ErrApplicationSignatureMismatch: "Application signature does not verify",
	ErrApplicationCounterReplayed:   "Application packet counter did not advance",
	ErrNetworkCounterReused:         "Network packet counter was already used",

	// Component resolution errors
	ErrComponentRefNotFound: "Component reference key not found in component definitions",

	// Resolution errors

	// Internal errors
	ErrInternalDecodePanic:        "Internal error: decoder panic recovered",
	ErrInternalParseError:         "Internal error: failed to parse blueprint specification",
	ErrInvalidCryptoFieldType:     "Crypto field must be a string or integer",
	ErrInvalidRegistryPathSegment: "Registry path segment is empty or invalid",
	ErrInvalidModelCode:           "Model code must contain only lowercase alphanumeric characters and hyphens",
}

const unknownBlueprintErrorFmt = "Unknown blueprint error: %s"

// ResolveErrorMessage returns the human-readable message for an error token.
// Returns a formatted message if the token is unknown.
// unknownBlueprintErrorFmt labels tokens missing from the catalog.
func ResolveErrorMessage(token string) string {
	if msg, ok := errorMessages[token]; ok {
		return msg
	}
	return fmt.Sprintf(unknownBlueprintErrorFmt, token)
}

// ErrGitHubAppKeyPEM reports a GitHub App private key that is not valid PEM.
var ErrGitHubAppKeyPEM = errors.New("failed to decode PEM block from github_app_private_key")
