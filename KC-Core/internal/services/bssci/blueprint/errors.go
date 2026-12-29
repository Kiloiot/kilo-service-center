package blueprint

import "errors"

// Sentinel errors for expression evaluation. Decode errors surface to callers
// wrapped in blueprint.DecodeError details, so the exact message text is part
// of the decode diagnostics contract.
var (
	// errUnexpectedEndOfExpression reports an expression that ends before an operand.
	errUnexpectedEndOfExpression = errors.New("unexpected end of expression")
	// errMissingClosingParen reports an unbalanced parenthesized expression.
	errMissingClosingParen = errors.New("missing closing parenthesis")
	// errExpressionTooDeep reports an expression nested beyond maxExpressionDepth.
	errExpressionTooDeep = errors.New("expression is nested too deeply")
	// errUnexpectedToken reports text that does not belong at its place in an expression.
	errUnexpectedToken = errors.New("unexpected text")
	// errFunctionOnText reports a func on a component that is neither numeric nor boolean.
	errFunctionOnText = errors.New("func needs a numeric or boolean component")
	// errAbsentOperand reports a component without a value in this payload.
	errAbsentOperand = errors.New("operand is not present in this payload")
)

// Error format strings for failures that carry positional or value context.
const (
	errFmtFormatIDNotInBlueprint = "format_id=%d (%s) not found in blueprint"
	errFmtPayloadBitsShort       = "need %d bits at bit %d, payload has %d bits"
	errFmtPayloadBitsUnused      = "blueprint describes %d of %d payload bits"
	errFmtPayloadBitsRead        = "components read more than %d bits"
	errFmtTextNotUTF8            = "text field is not valid UTF-8"
	errFmtPayloadBitsPartial     = "%d remaining bits are not whole bytes"
	errFmtComponentDetail        = "component %q: %s"
	errFmtAtPosition             = "%w at position %d"
	errFmtUnexpectedCharacter    = "unexpected character %q"
	errFmtInvalidNumber          = "invalid number: %s"
	errFmtExpressionTooLong      = "expression is longer than %d characters"
	errFmtComponentNotNumeric    = "component %q is not numeric"
	errFmtComponentUnknown       = "component %q is not available here"
	errFmtFunctionUnknown        = "unknown function %q"
	errFmtFunctionArguments      = "function %s takes %d arguments, got %d"
	errFmtCalibrationKeyNotFound = "calibration key '%s' not found"
	errFmtCalibrationNotNumeric  = "calibration key '%s' is not a number"
	errFmtCounterNotAdvanced     = "packet counter %d is not above the last accepted %d"
	errFmtCounterRecorded        = "packet counter %d is already recorded"
	errFmtNoPayloadOpener        = "no opener for crypto mode 0x%02X"
)

// Details of application layer refusals.
const (
	detailNoEndpoint       = "a preview has no endpoint to take the application key from"
	detailCountedSignature = "the signature verifies with no application packet counter that can follow"
)

// errApplicationLayerUnavailable marks a failure to read or record application layer state.
var errApplicationLayerUnavailable = errors.New("application layer state is unavailable")

// errNilApplicationLayer rejects a decoder built without application session keys, packet counters or the numbers heard.
var errNilApplicationLayer = errors.New("blueprint decoder: application session keys, packet counters and the numbers heard are required")

// errWrapListUnpinned prefixes a failed read of a tenant's endpoints without a snapshot.
const errWrapListUnpinned = "list endpoints without a snapshot"

// errNilSnapshotOnlyModes rejects a resolver built without the tenant switch reader.
var errNilSnapshotOnlyModes = errors.New("blueprint resolver: snapshot-only mode reader is required")

// errNilPinDependency rejects a pin service built without its resolver, endpoint store or clock.
var errNilPinDependency = errors.New("blueprint pin service: resolver, endpoint store and clock are required")
