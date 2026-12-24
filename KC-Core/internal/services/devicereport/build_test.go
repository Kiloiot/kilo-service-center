package devicereport

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBuild_ADeviceWithoutADefinitionIsConfirmedNone(t *testing.T) {
	r := newExport(t, 1).baseline().endpoint(1, "70b3d5670000000a", nil).report()
	assert.Equal(t, DefinitionNone, deviceByEUI(t, r, "70b3d5670000000a").Definition)
}

func TestBuild_AUnknownModelMakesTheAnswerIncomplete(t *testing.T) {
	b := newExport(t, 1).baseline().endpoint(1, "70b3d5670000000a", map[string]any{"device_model_id": "22222222-2222-2222-2222-222222222222"})
	r := b.report()
	d := deviceByEUI(t, r, "70b3d5670000000a")
	assert.Contains(t, d.Incomplete, "not in the export")
	assert.Equal(t, groupIncomplete, d.Decision)
	assert.Equal(t, 1, r.IncompleteDevice)
}

func TestBuild_UnprotectedFormatsAreListedAndBlock(t *testing.T) {
	r := newExport(t, 1).baseline().blueprint("0").endpoint(1, "70b3d5670000000a", nil).report()
	d := deviceByEUI(t, r, "70b3d5670000000a")
	require.Len(t, d.Unprotected, 1)
	assert.Contains(t, d.Decision, "Decide")
	assert.False(t, d.Evidence.ReadingsProtected)
}

func TestBuild_AProtectedDeviceWithNothingOpenIsReady(t *testing.T) {
	r := newExport(t, 1).baseline().blueprint("65").endpoint(1, "70b3d5670000000a", map[string]any{"pre_attach": false, "network_key_stored": false}).report()
	d := deviceByEUI(t, r, "70b3d5670000000a")
	assert.Equal(t, DefinitionFound, d.Definition)
	assert.Equal(t, groupReady, d.Decision)
	assert.True(t, d.Evidence.ReadingsProtected)
}

func TestBuild_ADeviceWhoseReadingsCannotBeOpenedIsNotCalledReadyWithoutANote(t *testing.T) {
	r := newExport(t, 1).baseline().blueprint("65").endpoint(1, "70b3d5670000000a", map[string]any{"pre_attach": false, "network_key_stored": false,
		"application_key_stored": false, "application_key_status": "not_set"}).report()
	assert.Equal(t, groupReadyWithNotes, deviceByEUI(t, r, "70b3d5670000000a").Decision)
}

func TestBuild_AContradictingRecordIsGroupedFirstAndDryRun(t *testing.T) {
	b := newExport(t, 1).baseline().blueprint("65").
		endpoint(1, "70b3d5670000000a", map[string]any{"pre_attach": false}).
		endpoint(2, "70b3d5670000000b", map[string]any{"pre_attach": false, "radio_attach": true})
	r := b.report()
	assert.Equal(t, groupContradicts, deviceByEUI(t, r, "70b3d5670000000a").Decision)
	require.Len(t, r.Corrections, 2)
	byEUI := map[string]Correction{}
	for _, c := range r.Corrections {
		byEUI[c.EUI] = c
	}
	never := byEUI["70b3d5670000000a"]
	assert.True(t, never.Applies)
	assert.NotEqual(t, never.FindingsBefore, never.FindingsAfter)
	attached := byEUI["70b3d5670000000b"]
	assert.False(t, attached.Applies)
	assert.Equal(t, attached.FindingsBefore, attached.FindingsAfter)
}

func TestBuild_CommandsAreClassifiedByWhereTheyAre(t *testing.T) {
	b := newExport(t, 1).baseline().endpoint(1, "70b3d5670000000a", nil).
		add("commands", map[string]any{"endpoint_id": 1, "waiting_in_server": 2, "reserved": 1, "held_by_station": 3,
			"uncertain": 1, "being_sent": 1, "at_offline_station": 2})
	d := deviceByEUI(t, b.report(), "70b3d5670000000a")
	assert.EqualValues(t, 8, d.Commands.Open())
	assert.EqualValues(t, 2, d.Commands.AtOfflineStation)
	assert.Equal(t, groupOpenWork, d.Decision)
}

func TestBuild_TrafficEvenAndBurstDifferVisibly(t *testing.T) {
	const minute = int64(60_000_000_000)
	even := map[string]any{"endpoint_id": 1, "readings": 60, "archived_readings": 0, "first_rx_ns": 0, "last_rx_ns": 60 * minute,
		"median_gap_ns": float64(minute), "shortest_gap_ns": minute, "peak_per_minute": 1}
	burst := map[string]any{"endpoint_id": 2, "readings": 60, "archived_readings": 0, "first_rx_ns": 0, "last_rx_ns": 60 * minute,
		"median_gap_ns": float64(1_000_000_000), "shortest_gap_ns": 1_000_000_000, "peak_per_minute": 55}
	b := newExport(t, 1).baseline().endpoint(1, "70b3d5670000000a", nil).endpoint(2, "70b3d5670000000b", nil).
		add("traffic", even).add("traffic", burst)
	r := b.report()
	a, c := deviceByEUI(t, r, "70b3d5670000000a").Traffic, deviceByEUI(t, r, "70b3d5670000000b").Traffic
	assert.Equal(t, PatternEven, a.Pattern)
	assert.Equal(t, PatternBurst, c.Pattern)
	assert.Equal(t, a.AveragePerMinute, c.AveragePerMinute)
	assert.Greater(t, c.Burstiness, 10*a.Burstiness)
}

func TestBuild_CounterHistoryNamesWhatIsProvenAndWhatIsUnknown(t *testing.T) {
	b := newExport(t, 1).baseline().
		endpoint(1, "70b3d5670000000a", nil).
		endpoint(2, "70b3d5670000000b", nil).
		endpoint(3, "70b3d5670000000c", nil).
		endpoint(4, "70b3d5670000000d", nil).
		endpoint(5, "70b3d5670000000e", nil).
		add("traffic", map[string]any{"endpoint_id": 4, "archived_readings": 9}).
		add("traffic", map[string]any{"endpoint_id": 5, "other_copies": 1}).
		add("counter", map[string]any{"endpoint_id": 2, "kind": "application", "counter": 41, "packet_cnt": 7, "rx_time": 100}).
		add("traffic", map[string]any{"endpoint_id": 3, "readings": 4, "archived_readings": 0, "first_rx_ns": 0, "last_rx_ns": 1,
			"peak_per_minute": 4})
	r := b.report()
	assert.Equal(t, CounterProvenEmpty, deviceByEUI(t, r, "70b3d5670000000a").Counter.State)
	known := deviceByEUI(t, r, "70b3d5670000000b").Counter
	assert.Equal(t, CounterHighestKnown, known.State)
	assert.EqualValues(t, 41, *known.Highest)
	for _, heard := range []string{"70b3d5670000000c", "70b3d5670000000d", "70b3d5670000000e"} {
		assert.Equal(t, CounterHistoryUnknown, deviceByEUI(t, r, heard).Counter.State, heard)
	}
	assert.Equal(t, PatternOlder, deviceByEUI(t, r, "70b3d5670000000d").Traffic.Pattern)
}

func TestBuild_SignatureEvidenceIsKeptApartFromConfiguration(t *testing.T) {
	latestCnt, latestRx := int64(7), int64(100)
	b := newExport(t, 1).baseline().blueprint("65").
		endpoint(1, "70b3d5670000000a", nil).
		endpoint(2, "70b3d5670000000b", nil).
		add("counter", map[string]any{"endpoint_id": 1, "kind": "application", "counter": 41, "packet_cnt": 7, "rx_time": 100}).
		add("traffic", map[string]any{"endpoint_id": 1, "readings": 2, "archived_readings": 0, "first_rx_ns": 0, "last_rx_ns": 1,
			"peak_per_minute": 2, "latest_packet_cnt": latestCnt, "latest_rx_time": latestRx})
	r := b.report()
	proven := deviceByEUI(t, r, "70b3d5670000000a").Evidence
	assert.True(t, proven.ReadingsProtected)
	assert.Equal(t, TriYes, proven.SignatureEverChecked)
	assert.Equal(t, TriYes, proven.LatestSignatureChecked)
	never := deviceByEUI(t, r, "70b3d5670000000b").Evidence
	assert.True(t, never.ReadingsProtected)
	assert.Equal(t, TriNo, never.SignatureEverChecked)
}

func TestBuild_ColumnsThisVersionLacksAreNamed(t *testing.T) {
	b := newExport(t, 1)
	b.add("column", map[string]any{"name": columnRulesStatus, "available": false})
	b.add("tenant", map[string]any{"id": 1, "name": "Acme", "snapshot_only": nil})
	b.endpoint(1, "70b3d5670000000a", map[string]any{"rules_status": nil, "setup_number": nil, "session_number": nil, "application_key_status": nil})
	r := b.report()
	d := deviceByEUI(t, r, "70b3d5670000000a")
	assert.Contains(t, d.Rules, NotAvailable)
	assert.Equal(t, NotAvailable, d.SetupNumber)
	assert.Contains(t, r.Unavailable, columnRulesStatus)
}

func TestBuild_TablesOfLaterVersionsAreCountedNotClassified(t *testing.T) {
	b := newExport(t, 1)
	b.add("table", map[string]any{"name": "pending_joins", "available": true, "rows": 5})
	r := b.report()
	require.Len(t, r.OtherTables, 1)
	assert.Contains(t, r.OtherTables[0], "contents not classified")
}

func TestWriteReport_FilesAreReadableByTheirOwnerOnly(t *testing.T) {
	r := newExport(t, 1).baseline().blueprint("65").endpoint(1, "70b3d5670000000a", nil).report()
	dir := filepath.Join(t.TempDir(), "report")
	require.NoError(t, WriteReport(dir, r))
	for _, name := range []string{textReportName, jsonReportName} {
		info, err := os.Stat(filepath.Join(dir, name))
		require.NoError(t, err)
		assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())
	}
	text, err := os.ReadFile(filepath.Join(dir, textReportName))
	require.NoError(t, err)
	assert.Contains(t, string(text), "Summary: 1 devices")
	assert.Less(t, indexOf(string(text), "Summary"), indexOf(string(text), "== "))
}

func indexOf(text, part string) int { return strings.Index(text, part) }

func TestBuild_WhatKeepsTheOlderVersionFromSteppingBackIsCountedPerCompany(t *testing.T) {
	b := newExport(t, 1).baseline()
	b.add("holds", map[string]any{"tenant_id": 1, "open_joins": 2, "open_transmissions": 3, "waiting_acknowledgments": 1,
		"uncompleted_station_results": 4, "used_network_counters": 5, "protected_commands_sent": nil, "open_attempts": 0})
	r := b.report()
	require.Len(t, r.Companies, 1)
	holds := r.Companies[0].Holds
	assert.EqualValues(t, 2, *holds.OpenJoins)
	assert.EqualValues(t, 5, *holds.UsedNetworkCounters)
	assert.EqualValues(t, 0, *holds.OpenAttempts)
	assert.Nil(t, holds.ProtectedCommandsSent, "a table the schema lacks is not zero")

	var out strings.Builder
	require.NoError(t, Render(&out, r))
	assert.Contains(t, out.String(), "open joins: 2")
	assert.Contains(t, out.String(), "protected commands sent: "+NotAvailable)
}

// A database a step stopped in halfway is named as such before anything else.
func TestRender_AHalfFinishedSchemaChangeIsNamed(t *testing.T) {
	for _, dirty := range []bool{false, true} {
		report := newExport(t, 1).baseline().report()
		report.SchemaDirty = dirty
		var out strings.Builder
		require.NoError(t, Render(&out, report))
		assert.Equal(t, dirty, strings.Contains(out.String(), dirtySchemaText))
	}
}

func hasFinding(d DeviceReport, code string) bool {
	return slices.ContainsFunc(d.Findings, func(f FindingReport) bool { return f.Code == code })
}

func TestBuild_ADeviceServedTodayWithoutAJoinWouldFallSilent(t *testing.T) {
	joining := map[string]any{"pre_attach": false, "network_key_stored": false, "ep_status": "attached", "has_joined_session": false}
	with := func(extra map[string]any) map[string]any {
		fields := map[string]any{}
		for k, v := range joining {
			fields[k] = v
		}
		for k, v := range extra {
			fields[k] = v
		}
		return fields
	}
	b := newExport(t, 1).baseline().blueprint("65")
	b.endpoint(1, "70b3d56700000a01", with(nil))
	b.endpoint(2, "70b3d56700000a02", with(map[string]any{"has_joined_session": true, "active_sessions": 1}))
	b.endpoint(3, "70b3d56700000a03", with(map[string]any{"active_sessions": 0}))
	b.endpoint(4, "70b3d56700000a04", with(map[string]any{"ep_status": "detached"}))
	b.endpoint(5, "70b3d56700000a05", with(map[string]any{"pre_attach": true}))
	r := b.report()

	silent := deviceByEUI(t, r, "70b3d56700000a01")
	assert.True(t, hasFinding(silent, codeMissingJoin), "attached without a session")
	assert.Equal(t, "Decide: "+msgMissingJoin, silent.Decision)
	assert.False(t, hasFinding(deviceByEUI(t, r, "70b3d56700000a02"), codeMissingJoin), "attached with a joined session")
	assert.True(t, hasFinding(deviceByEUI(t, r, "70b3d56700000a03"), codeMissingJoin), "its session ended")
	assert.False(t, hasFinding(deviceByEUI(t, r, "70b3d56700000a04"), codeMissingJoin), "not attached")
	assert.False(t, hasFinding(deviceByEUI(t, r, "70b3d56700000a05"), codeMissingJoin), "pre-attached devices need no join")
	assert.Equal(t, 2, r.SilentWithSwitch)

	var out strings.Builder
	require.NoError(t, Render(&out, r))
	assert.Contains(t, out.String(), "Devices that would fall silent with the switch: 2")
	assert.Contains(t, out.String(), msgMissingJoin)
}

func TestBuild_CorrectingToPreAttachedRemovesTheMissingJoinReason(t *testing.T) {
	b := newExport(t, 1).baseline().blueprint("65")
	b.endpoint(1, "70b3d56700000b01", map[string]any{"pre_attach": false, "ep_status": "attached", "has_joined_session": false})
	r := b.report()
	require.Len(t, r.Corrections, 1)
	correction := r.Corrections[0]
	assert.True(t, correction.Applies)
	assert.Contains(t, correction.FindingsBefore, FindingReport{Code: codeMissingJoin, Message: msgMissingJoin, Blocking: true})
	for _, f := range correction.FindingsAfter {
		assert.NotEqual(t, codeMissingJoin, f.Code)
	}
}
