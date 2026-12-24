package devicereport

import (
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
)

// Render writes the human report: counts first, then devices grouped by what has to be decided.
func Render(out io.Writer, report *Report) error {
	w := &lineWriter{out: out}
	w.line(titleText)
	w.linef(exportLineFmt, report.ExportedAt.Format(timeLayout), report.SchemaVersion)
	if report.SchemaDirty {
		w.line(dirtySchemaText)
	}
	w.line(privateText)
	w.blank()
	renderSummary(w, report)
	renderGroups(w, report)
	renderDryRun(w, report)
	renderCompanies(w, report)
	renderGaps(w, report)
	return w.err
}

type lineWriter struct {
	out io.Writer
	err error
}

func (w *lineWriter) line(text string) {
	if w.err == nil {
		_, w.err = io.WriteString(w.out, text+"\n")
	}
}
func (w *lineWriter) linef(format string, args ...any) { w.line(fmt.Sprintf(format, args...)) }
func (w *lineWriter) blank()                           { w.line("") }

func groupsOf(report *Report) (names []string, byName map[string][]DeviceReport) {
	byName = map[string][]DeviceReport{}
	for _, d := range report.Devices {
		if _, seen := byName[d.Decision]; !seen {
			names = append(names, d.Decision)
		}
		byName[d.Decision] = append(byName[d.Decision], d)
	}
	slices.SortStableFunc(names, func(a, b string) int { return groupRank(a) - groupRank(b) })
	return names, byName
}

// Order of the groups in the report: what blocks first, what is ready last.
const (
	rankIncomplete = iota
	rankContradicts
	rankOpenWork
	rankNeedsDecision
	rankReadyWithNotes
	rankReady
)

func groupRank(name string) int {
	switch name {
	case groupIncomplete:
		return rankIncomplete
	case groupContradicts:
		return rankContradicts
	case groupOpenWork:
		return rankOpenWork
	case groupReadyWithNotes:
		return rankReadyWithNotes
	case groupReady:
		return rankReady
	}
	return rankNeedsDecision
}

func renderSummary(w *lineWriter, report *Report) {
	w.linef(summaryFmt, len(report.Devices), len(report.Companies))
	names, byName := groupsOf(report)
	for _, name := range names {
		w.linef(summaryGroupFmt, len(byName[name]), name)
	}
	var open, offline int64
	for _, d := range report.Devices {
		open += d.Commands.Open()
		offline += d.Commands.AtOfflineStation
	}
	w.linef(summaryCommandsFmt, open, offline)
	w.linef(summarySilentFmt, report.SilentWithSwitch)
	w.linef(summaryCorrectionsFmt, len(report.Corrections))
	w.blank()
}

func renderGroups(w *lineWriter, report *Report) {
	names, byName := groupsOf(report)
	for _, name := range names {
		w.linef(groupFmt, name, len(byName[name]))
		for _, d := range byName[name] {
			renderDevice(w, d)
		}
		w.blank()
	}
}

func renderDevice(w *lineWriter, d DeviceReport) {
	w.linef(deviceFmt, d.CompanyName, d.EUI, d.Name, d.Direction)
	w.linef(deviceDefinitionFmt, d.Definition, formatList(d.Formats))
	if len(d.Unprotected) > 0 {
		w.linef(deviceUnprotectedFmt, formatList(d.Unprotected))
	}
	w.linef(deviceKeysFmt, d.KeyStored, d.Evidence.NetworkKeyStored, d.Evidence.ApplicationKeyStored, d.Session)
	w.linef(deviceNumbersFmt, d.SetupNumber, d.SessionNum, d.Rules)
	for _, c := range d.Contradicts {
		w.linef(deviceContradictionFmt, c)
	}
	for _, f := range d.Findings {
		w.linef(deviceFindingFmt, blockingWord(f.Blocking), f.Message)
	}
	e := d.Evidence
	w.linef(deviceEvidenceFmt, e.ReadingsProtected, e.LastDecoding, e.SignatureEverChecked, e.LatestSignatureChecked, e.SignatureEvidenceReason)
	c := d.Commands
	w.linef(deviceCommandsFmt, c.WaitingInServer, c.Reserved, c.Uncertain, c.HeldByStation, c.BeingSent, c.AtOfflineStation)
	w.linef(deviceCounterFmt, counterText(d.Counter))
	w.linef(deviceTrafficFmt, trafficText(d.Traffic))
	if d.Incomplete != "" {
		w.linef(deviceIncompleteFmt, d.Incomplete)
	}
}

func blockingWord(blocking bool) string {
	if blocking {
		return wordBlocks
	}
	return wordNotes
}

func formatList(formats []FormatReport) string {
	if len(formats) == 0 {
		return noneListText
	}
	parts := make([]string, 0, len(formats))
	for _, f := range formats {
		parts = append(parts, fmt.Sprintf(formatItemFmt, f.Direction, f.FormatID, f.Mode))
	}
	return strings.Join(parts, "; ")
}

func counterText(c CounterHistory) string {
	if c.Highest != nil {
		return fmt.Sprintf(counterKnownFmt, c.State, c.Kind, *c.Highest)
	}
	return fmt.Sprintf(counterReasonFmt, c.State, c.Reason)
}

func trafficText(t TrafficReport) string {
	if t.Readings == 0 {
		return t.Pattern
	}
	median := noneListText
	if t.MedianGapSeconds != nil {
		median = fmt.Sprintf("%.1fs", *t.MedianGapSeconds)
	}
	return fmt.Sprintf(trafficFmt, t.Pattern, t.Readings, t.ArchivedReadings, t.AveragePerMinute, t.PeakPerMinute, t.Burstiness, median)
}

func renderDryRun(w *lineWriter, report *Report) {
	w.linef(dryRunTitleFmt, len(report.Corrections))
	for _, c := range report.Corrections {
		w.linef(dryRunItemFmt, c.EUI, c.Name, c.Change, c.Applies, c.Reason)
		w.linef(dryRunBeforeFmt, findingCodes(c.FindingsBefore))
		w.linef(dryRunAfterFmt, findingCodes(c.FindingsAfter))
	}
	w.blank()
}

func findingCodes(findings []FindingReport) string {
	if len(findings) == 0 {
		return noneListText
	}
	codes := make([]string, 0, len(findings))
	for _, f := range findings {
		codes = append(codes, f.Code)
	}
	return strings.Join(codes, ", ")
}

func renderCompanies(w *lineWriter, report *Report) {
	w.line(companiesTitle)
	for _, c := range report.Companies {
		w.linef(companyFmt, c.Name, c.Stations, c.StationsOnline)
		w.linef(holdsFmt, holdsText(c.Holds))
		for _, center := range c.Centers {
			w.linef(centerFmt, center.EUI, center.Status, offlineWord(center.Offline))
		}
	}
	w.blank()
}

func holdsText(h HoldsReport) string {
	parts := []string{
		fmt.Sprintf(holdFmt, holdOpenJoins, countText(h.OpenJoins)),
		fmt.Sprintf(holdFmt, holdUnsettled, countText(h.OpenTransmissions)),
		fmt.Sprintf(holdFmt, holdWaitingAcknowledgments, countText(h.WaitingAcknowledgments)),
		fmt.Sprintf(holdFmt, holdStationResults, countText(h.UncompletedStationResults)),
		fmt.Sprintf(holdFmt, holdNetworkCounters, countText(h.UsedNetworkCounters)),
		fmt.Sprintf(holdFmt, holdProtectedCommands, countText(h.ProtectedCommandsSent)),
		fmt.Sprintf(holdFmt, holdOpenAttempts, countText(h.OpenAttempts)),
	}
	return strings.Join(parts, ", ")
}

func countText(n *int64) string {
	if n == nil {
		return NotAvailable
	}
	return strconv.FormatInt(*n, 10)
}

func offlineWord(offline bool) string {
	if offline {
		return wordOffline
	}
	return wordOnline
}

func renderGaps(w *lineWriter, report *Report) {
	w.line(gapsTitle)
	for _, name := range report.Unavailable {
		w.linef(gapItemFmt, name, NotAvailable)
	}
	for _, line := range report.OtherTables {
		w.linef(gapOtherFmt, line)
	}
}
