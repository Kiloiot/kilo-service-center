// Package eventview decides what a viewer sees of stored events that name base stations.
package eventview

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/bssci"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/logger"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/stationview"
	"github.com/Kiloiot/kilo-service-center/KC-DB/common/validation"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/mioty"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

// StationSight resolves which base stations a caller may know.
type StationSight interface {
	Sight(ctx context.Context, viewer stationview.Viewer, euis ...uint64) (stationview.Sight, error)
}

// ErrStationView reports a failed lookup of the caller's base stations.
var ErrStationView = errors.New("find the caller's base stations")

const logMsgStationViewFailed = "failed to find the caller's base stations"

// View shows stored events the way their viewer may see them.
type View struct {
	stations StationSight
	logger   logger.Logger
}

// New creates the view over the stations a caller may know.
func New(stations StationSight, log logger.Logger) *View {
	return &View{stations: stations, logger: log}
}

// aboutStation are filed under the station's owner and describe the
// station itself, so they name it however its registration has since changed.
var aboutStation = map[string]bool{
	models.EventTypeBSRegistered:              true,
	models.EventTypeBSUpdated:                 true,
	models.EventTypeBSDeregistered:            true,
	models.EventTypeCertificateGenerated:      true,
	models.EventTypeBaseStationOnline:         true,
	models.EventTypeBaseStationOffline:        true,
	models.EventTypeBaseStationPingSent:       true,
	models.EventTypeBaseStationPingAnswered:   true,
	models.EventTypeBaseStationStatusAnswered: true,
	models.EventTypeConnectionError:           true,
	models.EventTypeSessionPendingOpDropped:   true,
	models.EventTypeSessionResumeRefused:      true,
}

// stationDetailKeys are the details that name a base station or hold what it
// received; an event naming a station the viewer may not know loses them all.
var stationDetailKeys = []string{
	models.EventDetailKeyBsEui, models.EventDetailKeyBaseStationName, models.EventDetailKeyBaseStationID,
	models.EventDetailKeyRxTime, models.EventDetailKeyRssi, models.EventDetailKeySnr,
	detailKeyEqSnr, models.EventDetailKeyDlRxSnr, models.EventDetailKeyDlRxRssi,
}

var (
	stationSignalText = regexp.MustCompile(`: SNR=-?[0-9.]+ dB, RSSI=-?[0-9.]+ dBm`)
	// euiText is a number that may be a station's; a downlink payload of eight bytes looks the same.
	euiText     = regexp.MustCompile(`\b[0-9A-Fa-f]{16}\b`)
	payloadText = "payload "
)

const (
	jsonNull = "null"
	// detailKeyEqSnr has no shared name: only an attach event carries it.
	detailKeyEqSnr = "eqSnr"
	anyCaseText    = `(?i)`
)

// eventStations are the station numbers one event names, as an event of an
// older release wrote it: unfiltered, by their real numbers.
type eventStations struct {
	// unreadable is a bsEui detail that is not a station number.
	unreadable bool
	// detail is the station the details name; zero when none.
	detail uint64
	name   string
	// source is the station the event is filed under; zero when its source is no station.
	source uint64
	// inText are the numbers in title and description other than the endpoint's and a payload.
	inText []uint64
}

func (e *eventStations) all() []uint64 {
	euis := append([]uint64(nil), e.inText...)
	if e.detail != 0 {
		euis = append(euis, e.detail)
	}
	if e.source != 0 {
		euis = append(euis, e.source)
	}
	return euis
}

// Events removes, from events stored before only the viewer's own stations
// were named, every station the viewer may not know: its number and name and
// the signal it measured, in the source, the details, the title and the
// description. One lookup serves the whole page; an administrator sees all.
func (v *View) Events(ctx context.Context, tenantID int64, rows []*models.SystemEvent) ([]*models.SystemEvent, error) {
	viewer := stationview.Caller(ctx, tenantID)
	if viewer.Admin || len(rows) == 0 {
		return rows, nil
	}
	named := make([]*eventStations, len(rows))
	var euis []uint64
	for i, row := range rows {
		if aboutStation[row.EventType] {
			continue
		}
		named[i] = stationsOfEvent(row)
		euis = append(euis, named[i].all()...)
	}
	sight, err := v.sightOf(ctx, viewer, tenantID, euis)
	if err != nil {
		return nil, err
	}
	seen := make([]*models.SystemEvent, len(rows))
	for i, row := range rows {
		seen[i] = row
		if named[i] != nil {
			seen[i] = withoutForeignStations(row, named[i], sight)
		}
	}
	return seen, nil
}

func (v *View) sightOf(ctx context.Context, viewer stationview.Viewer, tenantID int64, euis []uint64) (stationview.Sight, error) {
	if len(euis) == 0 {
		return stationview.Sight{}, nil
	}
	sight, err := v.stations.Sight(ctx, viewer, euis...)
	if err != nil {
		v.logger.ErrorContext(ctx, logMsgStationViewFailed, logger.FieldTenantID, tenantID, logger.FieldError, err)
		return stationview.Sight{}, fmt.Errorf("%w: %w", ErrStationView, err)
	}
	return sight, nil
}

// stationsOfEvent reads every station an event names; a bsEui that cannot be read counts as one.
func stationsOfEvent(row *models.SystemEvent) *eventStations {
	found := &eventStations{}
	var raw struct {
		BsEui json.RawMessage `json:"bsEui"`
		EpEui string          `json:"epEui"`
		Name  string          `json:"baseStationName"`
	}
	if len(row.Details) > 0 && json.Unmarshal(row.Details, &raw) != nil {
		found.unreadable = true
	}
	found.name = raw.Name
	var bsEui string
	switch {
	case len(raw.BsEui) == 0 || string(raw.BsEui) == jsonNull:
	case json.Unmarshal(raw.BsEui, &bsEui) != nil:
		found.unreadable = true
	case bsEui == "" || bsEui == bssci.BaseStationNone:
	default:
		eui, err := validation.ParseEUI(bsEui)
		if err != nil {
			found.unreadable = true
		}
		found.detail = eui
	}
	endpoint := endpointOf(row, raw.EpEui)
	found.inText = numbersInText(row.Title+"\n"+row.Description, endpoint)
	if row.SourceType == mioty.SourceTypeBaseStation {
		if source := numbersInText(row.SourceName, endpoint); len(source) > 0 {
			found.source = source[0]
		}
	}
	return found
}

// endpointOf is the number of the endpoint an event is about, from its details or its source; zero when it names none.
func endpointOf(row *models.SystemEvent, detail string) uint64 {
	if endpoint, err := validation.ParseEUI(detail); err == nil {
		return endpoint
	}
	if row.SourceType != mioty.SourceTypeEndpoint {
		return 0
	}
	endpoint, err := validation.ParseEUI(row.SourceName)
	if err != nil {
		return 0
	}
	return endpoint
}

// numbersInText lists the station numbers a text names; the endpoint's own and a payload are not stations.
func numbersInText(text string, endpoint uint64) []uint64 {
	var euis []uint64
	for _, at := range euiText.FindAllStringIndex(text, -1) {
		if strings.HasSuffix(text[:at[0]], payloadText) {
			continue
		}
		eui, err := validation.ParseEUI(text[at[0]:at[1]])
		if err != nil || eui == endpoint {
			continue
		}
		euis = append(euis, eui)
	}
	return euis
}

// withoutForeignStations is the event as the viewer may see it; the same row when it names no foreign station.
func withoutForeignStations(row *models.SystemEvent, named *eventStations, sight stationview.Sight) *models.SystemEvent {
	foreignDetail := named.unreadable || (named.detail != 0 && !sight.Shows(named.detail))
	var foreign []uint64
	for _, eui := range named.inText {
		if !sight.Shows(eui) {
			foreign = append(foreign, eui)
		}
	}
	if foreignDetail && named.detail != 0 {
		foreign = append(foreign, named.detail)
	}
	foreignSource := named.source != 0 && !sight.Shows(named.source)
	if !foreignDetail && !foreignSource && len(foreign) == 0 {
		return row
	}
	hidden := *row
	if foreignSource {
		hidden.SourceName = ""
	}
	if foreignDetail {
		hidden.Details = withoutStationDetails(row.Details)
	}
	hidden.Title = withoutStationText(row.Title, named, foreign, named.unreadable)
	hidden.Description = withoutStationText(row.Description, named, foreign, named.unreadable)
	if foreignDetail || len(foreign) > 0 {
		hidden.Description = stationSignalText.ReplaceAllString(hidden.Description, "")
	}
	return &hidden
}

// emptyDetails stands for details that cannot be read.
var emptyDetails = json.RawMessage(`{}`)

func withoutStationDetails(details json.RawMessage) json.RawMessage {
	var raw map[string]json.RawMessage
	if json.Unmarshal(details, &raw) != nil {
		return emptyDetails
	}
	for _, key := range stationDetailKeys {
		delete(raw, key)
	}
	out, err := json.Marshal(raw)
	if err != nil {
		return emptyDetails
	}
	return out
}

// withoutStationText puts the label of another tenant's station where text
// names a foreign station by its label or number; an unreadable detail makes every number of the text foreign.
func withoutStationText(text string, named *eventStations, foreign []uint64, everything bool) string {
	if named.name != "" && named.detail != 0 {
		text = replaceFold(text, fmt.Sprintf("%s (%s)", named.name, mioty.FormatEUI64(named.detail)), bssci.ForeignStationLabel)
	}
	sort.Slice(foreign, func(i, j int) bool { return foreign[i] < foreign[j] })
	for _, eui := range foreign {
		text = replaceFold(text, mioty.FormatEUI64(eui), bssci.ForeignStationLabel)
	}
	if everything {
		for _, eui := range named.inText {
			text = replaceFold(text, mioty.FormatEUI64(eui), bssci.ForeignStationLabel)
		}
	}
	return text
}

func replaceFold(text, old, replacement string) string {
	return regexp.MustCompile(anyCaseText+regexp.QuoteMeta(old)).ReplaceAllLiteralString(text, replacement)
}

// SearchedAsSeen names, for a viewer who may not know every station, the event
// types a search or a grouping reads whole; every other event that names a station of another
// tenant is found only by what the viewer sees of it. Nil limits nothing.
func (v *View) SearchedAsSeen(ctx context.Context, tenantID int64) []string {
	if stationview.Caller(ctx, tenantID).Admin {
		return nil
	}
	types := make([]string, 0, len(aboutStation))
	for eventType := range aboutStation {
		types = append(types, eventType)
	}
	sort.Strings(types)
	return types
}
