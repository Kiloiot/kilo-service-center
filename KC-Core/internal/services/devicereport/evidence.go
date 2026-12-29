package devicereport

import (
	"slices"
	"time"

	specs "github.com/Kiloiot/kilo-service-center/KC-Core/pkg/blueprint"
)

const lastDecodingNone = "no reading stored"

func counterRows(s *Snapshot, id int64) []CounterRow { return s.Counters[id] }

// counterHistoryOf separates a counter proven empty from one that is simply unknown.
func counterHistoryOf(s *Snapshot, row EndpointRow) CounterHistory {
	rows := counterRows(s, row.ID)
	traffic := s.Traffic[row.ID]
	switch {
	case !s.Tables[tableApplicationCounters].Available:
		return CounterHistory{State: CounterHistoryUnknown, Reason: reasonTableAbsent}
	case len(rows) > 0:
		top := slices.MaxFunc(rows, func(a, b CounterRow) int { return int(a.Counter - b.Counter) })
		return CounterHistory{State: CounterHighestKnown, Kind: top.Kind, Highest: &top.Counter}
	case traffic.neverHeard():
		return CounterHistory{State: CounterProvenEmpty, Reason: reasonNoRows}
	}
	return CounterHistory{State: CounterHistoryUnknown, Reason: reasonRowAbsent}
}

// evidenceOf keeps what is configured, stored and observed apart.
func evidenceOf(s *Snapshot, row EndpointRow, spec *specs.Spec) EvidenceReport {
	traffic := s.Traffic[row.ID]
	evidence := EvidenceReport{
		NetworkKeyStored: row.NetworkKeyStored, ApplicationKeyStored: row.ApplicationKeyStored,
		LastDecoding:         lastDecodingNone,
		SignatureEverChecked: TriUnknown, LatestSignatureChecked: TriUnknown,
	}
	if traffic.LatestDecodeStatus != nil {
		evidence.LastDecoding = *traffic.LatestDecodeStatus
	}
	modes := uplinkModes(spec)
	evidence.ReadingsProtected = len(modes) > 0 && !slices.ContainsFunc(modes, func(m specs.ModeDescription) bool { return !m.ProtectsSharedNetwork() })
	switch {
	case spec == nil:
		evidence.SignatureEvidenceReason = reasonNoDefinition
	case !slices.ContainsFunc(modes, func(m specs.ModeDescription) bool { return m.Authenticated }):
		evidence.SignatureEverChecked, evidence.LatestSignatureChecked = TriNone, TriNone
		evidence.SignatureEvidenceReason = reasonNoProtected
	default:
		evidence.SignatureEverChecked, evidence.LatestSignatureChecked, evidence.SignatureEvidenceReason =
			signatureEvidence(s, row, modes, traffic)
	}
	return evidence
}

func uplinkModes(spec *specs.Spec) []specs.ModeDescription {
	if spec == nil {
		return nil
	}
	var modes []specs.ModeDescription
	for i := range spec.Uplink {
		mode, _ := modeOf(&spec.Uplink[i])
		modes = append(modes, mode)
	}
	return modes
}

// signatureEvidence reads what a stored counter proves: an application counter advances only after the
// signature passed; a network counter does so only when every format that counts on it is signed.
func signatureEvidence(s *Snapshot, row EndpointRow, modes []specs.ModeDescription, traffic TrafficRow) (ever, latest Tri, reason string) {
	rows := counterRows(s, row.ID)
	if !s.Tables[tableApplicationCounters].Available {
		return TriUnknown, TriUnknown, reasonTableAbsent
	}
	if len(rows) == 0 {
		if traffic.neverHeard() {
			return TriNo, TriNo, reasonNoReadings
		}
		return TriUnknown, TriUnknown, reasonRowAbsent
	}
	proving := slices.IndexFunc(rows, func(r CounterRow) bool { return provesSignature(r, modes) })
	if proving < 0 {
		return TriUnknown, TriUnknown, reasonNetworkMix
	}
	ever = TriYes
	if traffic.LatestPacketCnt != nil && traffic.LatestRxTime != nil &&
		rows[proving].PacketCnt == *traffic.LatestPacketCnt && rows[proving].RxTime == *traffic.LatestRxTime {
		return ever, TriYes, reasonCounterRow
	}
	return ever, TriUnknown, reasonLatestOther
}

func provesSignature(r CounterRow, modes []specs.ModeDescription) bool {
	switch r.Kind {
	case counterKindApplication:
		return true
	case counterKindNetwork:
		for _, m := range modes {
			if m.Counter == specs.CounterNetwork && !m.Authenticated {
				return false
			}
		}
		return true
	}
	return false
}

func patternWithoutReadings(row TrafficRow) string {
	if row.neverHeard() {
		return PatternNone
	}
	return PatternOlder
}

// trafficOf measures how a device sends from its stored readings; the peak of one minute against the
// average over the whole span tells an even sender from a burst.
func trafficOf(row TrafficRow) TrafficReport {
	if row.Readings == 0 {
		return TrafficReport{ArchivedReadings: row.ArchivedReadings, Pattern: patternWithoutReadings(row)}
	}
	report := TrafficReport{
		Readings: row.Readings, ArchivedReadings: row.ArchivedReadings, PeakPerMinute: row.PeakPerMinute,
		First: instant(row.FirstRxNs), Last: instant(row.LastRxNs),
	}
	if row.MedianGapNs != nil {
		seconds := *row.MedianGapNs / nsPerSecond
		report.MedianGapSeconds = &seconds
	}
	if row.ShortestGapNs != nil {
		seconds := float64(*row.ShortestGapNs) / nsPerSecond
		report.ShortestGapSecs = &seconds
	}
	minutes := max(float64(row.LastRxNs-row.FirstRxNs)/nsPerMinute, shortestSpanMinutes)
	report.AveragePerMinute = float64(row.Readings) / minutes
	report.Burstiness = float64(row.PeakPerMinute) / report.AveragePerMinute
	report.Pattern = PatternEven
	if report.Burstiness >= burstRatio {
		report.Pattern = PatternBurst
	}
	return report
}

func instant(ns int64) *time.Time {
	t := time.Unix(0, ns).UTC()
	return &t
}
