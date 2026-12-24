// Package devicereport turns an export of a KiloCenter database into a private
// report about every mioty device: how it is protected, what evidence exists,
// what has to be decided before it moves to the new rules, and what a
// correction of a contradicting record would change. It reads a file and
// writes files; it never connects to a database.
package devicereport

import "errors"

// ExportFormatVersion is the only export format this program reads.
const ExportFormatVersion = 1

// Types of export lines.
const (
	lineHeader         = "header"
	lineColumn         = "column"
	lineTable          = "table"
	lineTenant         = "tenant"
	lineDeviceModel    = "device_model"
	lineBlueprint      = "blueprint"
	lineEndpoint       = "endpoint"
	lineCounter        = "counter"
	lineTraffic        = "traffic"
	lineCommands       = "commands"
	lineStations       = "stations"
	lineCenter         = "application_center"
	lineHolds          = "holds"
	lineEnd            = "end"
	exportLineMaxBytes = 64 << 20
)

// Columns and tables the export reports on, by their qualified names.
const (
	columnSetupNumber         = "endpoints.setup_number"
	columnSessionNumber       = "endpoints.session_number"
	columnApplicationKeyState = "endpoints.application_key_status"
	columnRulesStatus         = "endpoints.rules_status"
	tableApplicationCounters  = "application_packet_counters"
)

// Counter kinds as the store names them.
const (
	counterKindNetwork     = "network"
	counterKindApplication = "application"
)

// Statuses of an application center session that mean it is connected.
var connectedCenterStatuses = []string{"active", "resumed"}

// Messages of the refusals of an export.
var (
	ErrExportVersion    = errors.New("export format version is not supported")
	ErrExportIncomplete = errors.New("export incomplete")
	ErrExportMalformed  = errors.New("export line is malformed")
)

const (
	errFmtExportVersion   = "%w: %d, this program reads %d"
	errFmtLineTooLong     = "%w: a line is longer than %d bytes"
	errFmtLineMalformed   = "%w: line %d: %v"
	errFmtUnknownLineType = "%w: line %d: unknown type %q"
	errFmtCountMismatch   = "%w: %s lines: the end line counts %d, the file holds %d"
	errMsgNoHeader        = "no header line"
	errMsgNoEnd           = "no end line, the export stopped early"
	errMsgHeaderNotFirst  = "the first line is not the header"
	errMsgLineAfterEnd    = "a line follows the end line"
	errFmtIncomplete      = "%w: %s"
	errFmtModelMissing    = "%w: device model %s is not in the export"
	errFmtTenantMissing   = "%w: company %d is not in the export"
)

// Words of the report.
const (
	directionTwoWay   = "two-way"
	directionSendOnly = "send-only"
	directionUplink   = "uplink"
	directionDownlink = "downlink"
	rulesPrevious     = "previous"
	sessionOpen       = "open"
	sessionNone       = "none"
	keyYes            = "yes"
	keyNo             = "no"
	modeNoneText      = "none"
	modeFmtHex        = "0x%02x"
	modeFmtText       = "%s (%s)"
	modeJoiner        = " and "
	wordEncrypted     = "encrypted"
	wordSigned        = "signed"
	wordRolling       = "rolling key"
	nsPerSecond       = 1e9
	nsPerMinute       = 6e10
	// shortestSpanMinutes keeps readings within one minute from counting as a faster average than sent.
	shortestSpanMinutes = 1
	burstRatio          = 3.0
	groupContradicts    = "Correct the record first"
	groupOpenWork       = "Finish or take back open commands first"
	groupReady          = "Ready to move, nothing to decide"
	groupReadyWithNotes = "Ready to move, read the notes first"
	groupDecideFmt      = "Decide: %s"
	groupIncomplete     = "Answer missing: export incomplete"
	reasonNoProtected   = "the definition has no signed format"
	reasonNoRows        = "no counter row and no stored reading"
	reasonRowAbsent     = "no counter row, but readings are stored"
	reasonTableAbsent   = "the counters table does not exist in this version"
	reasonNetworkMix    = "the network counter advances without a check for some formats of the definition"
	reasonLatestOther   = "the counter row is not from the latest reading"
	reasonCounterRow    = "the counter row proves a check before it advanced"
	reasonNoReadings    = "no reading was ever accepted"
	reasonNoDefinition  = "no definition, so what a counter proves is unknown"
	changeSetPermKey    = "mark the device as using its permanent network key (pre-attached)"
	reasonRadioProven   = "the device has attached over the air, so the record is kept and needs a decision"
	reasonNoRadio       = "the device never attached over the air; it only holds a permanent key"
	codeMissingJoin     = "missing_join"
	msgMissingJoin      = "would fall silent with the switch: no over-the-air join on record"
	statusAttached      = "attached"
	contradictJoinKey   = "marked as joining over the air, but a permanent network key is stored"
	contradictNoAppKey  = "application key reported ready, but none is stored"
)

// Texts of the rendered report.
const (
	titleText                  = "mioty device report"
	privateText                = "Private: it names companies and devices. Do not upload or forward it."
	timeLayout                 = "2006-01-02 15:04:05 MST"
	dirtySchemaText            = "WARNING: a schema change stopped halfway in this database (dirty state). Restore the backup before any other step."
	exportLineFmt              = "Export read at %s, database schema version %d"
	summaryFmt                 = "Summary: %d devices of %d companies"
	summaryGroupFmt            = "  %5d  %s"
	summaryCommandsFmt         = "Open commands: %d, of them at offline stations: %d"
	summarySilentFmt           = "Devices that would fall silent with the switch: %d"
	summaryCorrectionsFmt      = "Records the dry run would correct: %d"
	groupFmt                   = "== %s (%d)"
	deviceFmt                  = "- %s / %s / %q, %s"
	deviceDefinitionFmt        = "    definition: %s; formats: %s"
	deviceUnprotectedFmt       = "    unprotected formats: %s"
	deviceKeysFmt              = "    key stored: %s (network: %t, application: %t); session: %s"
	deviceNumbersFmt           = "    setup number: %s; session number: %s; rules: %s"
	deviceContradictionFmt     = "    contradiction: %s"
	deviceFindingFmt           = "    finding (%s): %s"
	deviceEvidenceFmt          = "    readings protected by the definition: %t; last decoding: %s; signature ever checked: %s; signature of latest reading checked: %s (%s)"
	deviceCommandsFmt          = "    commands: waiting in server %d, reserved %d, uncertain %d, held by a station %d, being sent %d, at offline stations %d"
	deviceCounterFmt           = "    counter history: %s"
	deviceTrafficFmt           = "    traffic: %s"
	deviceIncompleteFmt        = "    export incomplete: %s"
	wordBlocks                 = "blocks"
	wordNotes                  = "note"
	wordOffline                = "offline"
	wordOnline                 = "connected"
	noneListText               = "none"
	formatItemFmt              = "%s %d %s"
	counterKnownFmt            = "%s: %s counter %d"
	counterReasonFmt           = "%s (%s)"
	trafficFmt                 = "%s: %d readings (+%d archived), %.2f per minute on average, busiest minute %d (%.1f times the average), median gap %s"
	dryRunTitleFmt             = "Dry run of corrections: %d contradicting records. Nothing was written."
	dryRunItemFmt              = "- %s %q: %s; would apply: %t (%s)"
	dryRunBeforeFmt            = "    findings before: %s"
	dryRunAfterFmt             = "    findings after:  %s"
	companiesTitle             = "Base stations and application centers per company"
	companyFmt                 = "- %s: %d stations, %d online"
	holdsFmt                   = "    keeps the older version from stepping back: %s"
	holdFmt                    = "%s: %s"
	holdOpenJoins              = "open joins"
	holdUnsettled              = "unsettled transmissions"
	holdWaitingAcknowledgments = "acknowledgments waiting for the result of their command"
	holdStationResults         = "uncompleted station results"
	holdNetworkCounters        = "devices with used network counters above the older one"
	holdProtectedCommands      = "protected commands sent"
	holdOpenAttempts           = "open attempts"
	centerFmt                  = "    application center %s: %s, %s"
	gapsTitle                  = "Not answered by this export"
	gapItemFmt                 = "- %s: %s"
	gapOtherFmt                = "- %s"
)

const jsonNull = "null"
