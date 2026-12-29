package devicereport

import "time"

// Tri says whether something is proven, proven absent, or not known.
type Tri string

// Answers of a Tri.
const (
	TriYes     Tri = "yes"
	TriNo      Tri = "no"
	TriUnknown Tri = "unknown"
	TriNone    Tri = "not applicable"
)

// NotAvailable is written where this version of the schema cannot answer.
const NotAvailable = "not available in this version"

// Definition answers: found, confirmed none, unreadable.
const (
	DefinitionFound      = "found"
	DefinitionNone       = "confirmed none"
	DefinitionUnreadable = "unreadable"
)

// FormatReport is one payload format of a device's definition and how it is protected.
type FormatReport struct {
	Direction string `json:"direction"`
	FormatID  uint8  `json:"formatId"`
	Name      string `json:"name"`
	Mode      string `json:"mode"`
	Protected bool   `json:"protected"`
}

// FindingReport is one finding of the activation check.
type FindingReport struct {
	Code     string `json:"code"`
	Message  string `json:"message"`
	Blocking bool   `json:"blocking"`
}

// EvidenceReport keeps apart what is configured, stored and observed.
type EvidenceReport struct {
	ReadingsProtected       bool   `json:"readingsProtected"`
	NetworkKeyStored        bool   `json:"networkKeyStored"`
	ApplicationKeyStored    bool   `json:"applicationKeyStored"`
	LastDecoding            string `json:"lastDecoding"`
	SignatureEverChecked    Tri    `json:"signatureEverChecked"`
	LatestSignatureChecked  Tri    `json:"latestSignatureChecked"`
	SignatureEvidenceReason string `json:"signatureEvidenceReason"`
}

// CommandReport counts open commands by where they are.
type CommandReport struct {
	WaitingInServer  int64 `json:"waitingInServer"`
	Reserved         int64 `json:"reserved"`
	HeldByStation    int64 `json:"heldByStation"`
	Uncertain        int64 `json:"uncertain"`
	BeingSent        int64 `json:"beingSent"`
	AtOfflineStation int64 `json:"atOfflineStation"`
}

// Open is the number of commands that are not finished.
func (c CommandReport) Open() int64 {
	return c.WaitingInServer + c.Reserved + c.HeldByStation + c.Uncertain + c.BeingSent
}

// CounterHistory is what is known about the packet counter of a device.
type CounterHistory struct {
	State   string `json:"state"`
	Kind    string `json:"kind,omitempty"`
	Highest *int64 `json:"highest,omitempty"`
	Reason  string `json:"reason,omitempty"`
}

// Counter history states.
const (
	CounterProvenEmpty    = "proven empty"
	CounterHighestKnown   = "known highest number"
	CounterHistoryUnknown = "unknown"
)

// TrafficReport describes how a device sends, from its stored readings.
type TrafficReport struct {
	Readings         int64      `json:"readings"`
	ArchivedReadings int64      `json:"archivedReadings"`
	First            *time.Time `json:"first,omitempty"`
	Last             *time.Time `json:"last,omitempty"`
	MedianGapSeconds *float64   `json:"medianGapSeconds,omitempty"`
	ShortestGapSecs  *float64   `json:"shortestGapSeconds,omitempty"`
	AveragePerMinute float64    `json:"averagePerMinute"`
	PeakPerMinute    int64      `json:"peakPerMinute"`
	Burstiness       float64    `json:"burstiness"`
	Pattern          string     `json:"pattern"`
}

// Traffic patterns.
const (
	PatternNone  = "no readings"
	PatternOlder = "no current readings, only archived ones or copies"
	PatternEven  = "even"
	PatternBurst = "bursty"
)

// DeviceReport is everything the report says about one device.
type DeviceReport struct {
	CompanyID   int64           `json:"companyId"`
	CompanyName string          `json:"companyName"`
	EUI         string          `json:"eui"`
	Name        string          `json:"name"`
	Direction   string          `json:"direction"`
	Definition  string          `json:"definition"`
	Formats     []FormatReport  `json:"formats"`
	Unprotected []FormatReport  `json:"unprotectedFormats"`
	KeyStored   string          `json:"keyStored"`
	Session     string          `json:"session"`
	SetupNumber string          `json:"setupNumber"`
	SessionNum  string          `json:"sessionNumber"`
	Contradicts []string        `json:"contradictions"`
	Rules       string          `json:"rulesStatus"`
	Findings    []FindingReport `json:"findings"`
	Evidence    EvidenceReport  `json:"evidence"`
	Commands    CommandReport   `json:"commands"`
	Counter     CounterHistory  `json:"counterHistory"`
	Traffic     TrafficReport   `json:"traffic"`
	Decision    string          `json:"decision"`
	Incomplete  string          `json:"incomplete,omitempty"`
}

// CenterReport is an application center as its latest session shows it.
type CenterReport struct {
	EUI     string `json:"eui"`
	Status  string `json:"status"`
	Offline bool   `json:"offline"`
}

// HoldsReport counts what keeps the older version from stepping back; a nil count is not available in this version.
type HoldsReport struct {
	OpenJoins                 *int64 `json:"openJoins"`
	OpenTransmissions         *int64 `json:"openTransmissions"`
	WaitingAcknowledgments    *int64 `json:"waitingAcknowledgments"`
	UncompletedStationResults *int64 `json:"uncompletedStationResults"`
	UsedNetworkCounters       *int64 `json:"usedNetworkCounters"`
	ProtectedCommandsSent     *int64 `json:"protectedCommandsSent"`
	OpenAttempts              *int64 `json:"openAttempts"`
}

// CompanyReport counts a company's stations and lists its application centers.
type CompanyReport struct {
	ID             int64          `json:"id"`
	Name           string         `json:"name"`
	Stations       int64          `json:"stations"`
	StationsOnline int64          `json:"stationsOnline"`
	Centers        []CenterReport `json:"applicationCenters"`
	Holds          HoldsReport    `json:"holdsOnSteppingBack"`
}

// Correction is what the dry run says about one contradicting record.
type Correction struct {
	CompanyID      int64           `json:"companyId"`
	EUI            string          `json:"eui"`
	Name           string          `json:"name"`
	Change         string          `json:"change"`
	Applies        bool            `json:"applies"`
	Reason         string          `json:"reason"`
	FindingsBefore []FindingReport `json:"findingsBefore"`
	FindingsAfter  []FindingReport `json:"findingsAfter"`
}

// Report is the whole result of reading one export.
type Report struct {
	ExportedAt       time.Time       `json:"exportedAt"`
	SchemaVersion    int64           `json:"schemaVersion"`
	SchemaDirty      bool            `json:"schemaDirty"`
	Devices          []DeviceReport  `json:"devices"`
	Companies        []CompanyReport `json:"companies"`
	Corrections      []Correction    `json:"dryRunOfCorrections"`
	Unavailable      []string        `json:"notAvailableInThisVersion"`
	OtherTables      []string        `json:"tablesNotClassified"`
	IncompleteDevice int             `json:"devicesWithIncompleteAnswers"`
	SilentWithSwitch int             `json:"devicesThatWouldFallSilent"`
}
