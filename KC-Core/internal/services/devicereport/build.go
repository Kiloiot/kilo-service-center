package devicereport

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/Kiloiot/kilo-service-center/KC-Core/internal/services/activation"
	"github.com/Kiloiot/kilo-service-center/KC-Core/internal/services/bssci/blueprint"
	specs "github.com/Kiloiot/kilo-service-center/KC-Core/pkg/blueprint"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/logger"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

// Build assembles the report of a verified export. A device whose definition cannot be looked up
// carries an incomplete answer; the caller turns that into a failing exit.
func Build(ctx context.Context, snapshot *Snapshot) (*Report, error) {
	resolver, err := blueprint.NewResolverService(logger.NewNop(), newCatalog(snapshot), newCatalog(snapshot))
	if err != nil {
		return nil, err
	}
	report := &Report{ExportedAt: snapshot.Header.ExportedAt, SchemaVersion: snapshot.Header.SchemaVersion, SchemaDirty: snapshot.Header.SchemaDirty}
	for _, row := range snapshot.Endpoints {
		device, correction := buildDevice(ctx, snapshot, resolver, row)
		report.Devices = append(report.Devices, device)
		if correction != nil {
			report.Corrections = append(report.Corrections, *correction)
		}
		if device.Incomplete != "" {
			report.IncompleteDevice++
		}
		if slices.ContainsFunc(device.Findings, func(f FindingReport) bool { return f.Code == codeMissingJoin }) {
			report.SilentWithSwitch++
		}
	}
	report.Companies = buildCompanies(snapshot)
	report.Unavailable, report.OtherTables = availability(snapshot)
	sort.SliceStable(report.Devices, func(i, j int) bool { return deviceOrder(report.Devices[i], report.Devices[j]) })
	return report, nil
}

func deviceOrder(a, b DeviceReport) bool {
	if a.CompanyID != b.CompanyID {
		return a.CompanyID < b.CompanyID
	}
	return a.EUI < b.EUI
}

func buildDevice(ctx context.Context, s *Snapshot, resolver *blueprint.ResolverService, row EndpointRow) (DeviceReport, *Correction) {
	endpoint := toEndpoint(row)
	device := DeviceReport{
		CompanyID: row.TenantID, CompanyName: s.Tenants[row.TenantID].Name, EUI: row.EUI, Name: row.Name,
		Direction: directionOf(row), KeyStored: yesNo(row.NetworkKeyStored || row.ApplicationKeyStored),
		Session: sessionText(row.ActiveSessions), Rules: rulesText(s, row),
		SetupNumber: numberText(s, columnSetupNumber, row.SetupNumber), SessionNum: numberText(s, columnSessionNumber, row.SessionNumber),
	}
	spec, state, err := definitionOf(ctx, resolver, endpoint)
	device.Definition = state
	if err != nil {
		device.Incomplete = err.Error()
	}
	device.Formats, device.Unprotected = formatsOf(spec)
	device.Contradicts = contradictions(s, row)
	device.Findings = findingsOf(row, endpoint, spec)
	device.Commands = commandsOf(s.Commands[row.ID])
	device.Traffic = trafficOf(s.Traffic[row.ID])
	device.Counter = counterHistoryOf(s, row)
	device.Evidence = evidenceOf(s, row, spec)
	device.Decision = decisionOf(device)
	return device, correctionOf(row, endpoint, spec, device)
}

func toEndpoint(row EndpointRow) *models.EndPoint {
	endpoint := &models.EndPoint{
		ID: row.ID, EUI: models.EUIFromString(row.EUI), Name: row.Name, TenantID: row.TenantID,
		Bidi: row.Bidi, PreAttach: row.PreAttach, DeviceModelID: row.DeviceModelID, BlueprintSnapshot: snapshotBytes(row.Snapshot),
		ApplicationKeyStatus: applicationKeyStatus(row),
		RulesStatus:          models.RulesStatus(valueOr(row.RulesStatus, rulesPrevious)),
	}
	if row.TypeEUI != nil {
		eui := models.EUIFromString(*row.TypeEUI)
		endpoint.TypeEUI = &eui
	}
	if row.SetupNumber != nil {
		endpoint.SetupNumber = *row.SetupNumber
	}
	if row.SessionNumber != nil {
		endpoint.SessionNumber = *row.SessionNumber
	}
	return endpoint
}

// applicationKeyStatus reads the column, or derives the status the older schema implies from the stored key.
func applicationKeyStatus(row EndpointRow) models.ApplicationKeyStatus {
	if row.ApplicationKeyStatus != nil {
		return models.ApplicationKeyStatus(*row.ApplicationKeyStatus)
	}
	if row.ApplicationKeyStored {
		return models.ApplicationKeyReady
	}
	return models.ApplicationKeyNotSet
}

// snapshotBytes turns the JSON null of an endpoint without a pinned definition into no snapshot.
func snapshotBytes(raw json.RawMessage) []byte {
	if string(raw) == jsonNull {
		return nil
	}
	return raw
}

func valueOr(value *string, fallback string) string {
	if value == nil {
		return fallback
	}
	return *value
}

func definitionOf(ctx context.Context, resolver *blueprint.ResolverService, endpoint *models.EndPoint) (*specs.Spec, string, error) {
	found, err := resolver.ResolveIgnoringMode(ctx, endpoint.TenantID, endpoint)
	switch {
	case err != nil:
		return nil, "", fmt.Errorf("%w: %w", ErrExportIncomplete, err)
	case found == nil:
		return nil, DefinitionNone, nil
	}
	spec, err := specs.ParseSpec(found.SpecJSON)
	if err != nil {
		return nil, DefinitionUnreadable, nil
	}
	return spec, DefinitionFound, nil
}

func directionOf(row EndpointRow) string {
	if row.Bidi {
		return directionTwoWay
	}
	return directionSendOnly
}

func yesNo(value bool) string {
	if value {
		return keyYes
	}
	return keyNo
}

func sessionText(active int64) string {
	if active > 0 {
		return sessionOpen
	}
	return sessionNone
}

func rulesText(s *Snapshot, row EndpointRow) string {
	if !s.ColumnAvailable(columnRulesStatus) || row.RulesStatus == nil {
		return rulesPrevious + " (" + NotAvailable + ")"
	}
	return *row.RulesStatus
}

func numberText(s *Snapshot, column string, value *int64) string {
	if !s.ColumnAvailable(column) || value == nil {
		return NotAvailable
	}
	return fmt.Sprint(*value)
}

func modeOf(format *specs.PayloadFormat) (specs.ModeDescription, bool) {
	mode, err := format.CryptoMode()
	if err != nil {
		return specs.CryptoModeNone.Describe(), false
	}
	return mode.Describe(), true
}

func modeText(d specs.ModeDescription) string {
	var words []string
	if d.Encrypted {
		words = append(words, wordEncrypted)
	}
	if d.Authenticated {
		words = append(words, wordSigned)
	}
	text := modeNoneText
	if len(words) > 0 {
		text = strings.Join(words, modeJoiner)
	}
	if d.ForwardSecret {
		text += ", " + wordRolling
	}
	return fmt.Sprintf(modeFmtText, fmt.Sprintf(modeFmtHex, uint8(d.Mode)), text)
}

func formatsOf(spec *specs.Spec) (all, unprotected []FormatReport) {
	if spec == nil {
		return nil, nil
	}
	add := func(direction string, formats []specs.PayloadFormat) {
		for i := range formats {
			mode, _ := modeOf(&formats[i])
			entry := FormatReport{
				Direction: direction, FormatID: formats[i].FormatID, Name: formats[i].Name,
				Mode: modeText(mode), Protected: mode.ProtectsSharedNetwork(),
			}
			all = append(all, entry)
			if !entry.Protected {
				unprotected = append(unprotected, entry)
			}
		}
	}
	add(directionUplink, spec.Uplink)
	add(directionDownlink, spec.Downlink)
	return all, unprotected
}

func contradictions(s *Snapshot, row EndpointRow) []string {
	var found []string
	if !row.PreAttach && row.NetworkKeyStored {
		found = append(found, contradictJoinKey)
	}
	if s.ColumnAvailable(columnApplicationKeyState) && row.ApplicationKeyStatus != nil &&
		*row.ApplicationKeyStatus == string(models.ApplicationKeyReady) && !row.ApplicationKeyStored {
		found = append(found, contradictNoAppKey)
	}
	return found
}

// findingsOf adds to the activation check the one fact only the export knows: a device served today
// that joins over the air has no joined session, so the new rules would stop serving it.
func findingsOf(row EndpointRow, endpoint *models.EndPoint, spec *specs.Spec) []FindingReport {
	var reports []FindingReport
	if !endpoint.PreAttach && row.Status == statusAttached && !row.HasJoinedSession {
		reports = append(reports, FindingReport{Code: codeMissingJoin, Message: msgMissingJoin, Blocking: true})
	}
	for _, f := range activation.Assess(activation.Facts{Endpoint: endpoint, Definition: spec}) {
		reports = append(reports, FindingReport{Code: f.Code, Message: f.Message, Blocking: f.Blocking})
	}
	return reports
}

func commandsOf(row CommandRow) CommandReport {
	return CommandReport{
		WaitingInServer: row.WaitingInServer, Reserved: row.Reserved, HeldByStation: row.HeldByStation,
		Uncertain: row.Uncertain, BeingSent: row.BeingSent, AtOfflineStation: row.AtOfflineStation,
	}
}

func decisionOf(d DeviceReport) string {
	switch {
	case d.Incomplete != "":
		return groupIncomplete
	case len(d.Contradicts) > 0:
		return groupContradicts
	case d.Commands.Open() > 0:
		return groupOpenWork
	}
	for _, f := range d.Findings {
		if f.Blocking {
			return fmt.Sprintf(groupDecideFmt, f.Message)
		}
	}
	if len(d.Findings) > 0 {
		return groupReadyWithNotes
	}
	return groupReady
}

func buildCompanies(s *Snapshot) []CompanyReport {
	ids := make([]int64, 0, len(s.Tenants))
	for id := range s.Tenants {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	var companies []CompanyReport
	for _, id := range ids {
		company := CompanyReport{ID: id, Name: s.Tenants[id].Name, Stations: s.Stations[id].Total, StationsOnline: s.Stations[id].Online}
		company.Holds = holdsOf(s.Holds[id])
		for _, c := range s.Centers[id] {
			company.Centers = append(company.Centers, CenterReport{EUI: c.EUI, Status: c.Status, Offline: !slices.Contains(connectedCenterStatuses, c.Status)})
		}
		companies = append(companies, company)
	}
	return companies
}
