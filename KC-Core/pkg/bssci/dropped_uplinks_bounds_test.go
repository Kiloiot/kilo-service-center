package bssci

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var droppedTestStart = time.Date(2026, time.December, 16, 9, 0, 0, 0, time.UTC)

func reportFor(t *testing.T, outcome droppedUplinkOutcome, key droppedUplinkKey) droppedUplinkReport {
	t.Helper()
	for _, report := range outcome.reports {
		if report.key == key {
			return report
		}
	}
	require.Failf(t, "no report", "no report for %+v in %+v", key, outcome.reports)
	return droppedUplinkReport{}
}

func TestDroppedUplinkTableOfCountOnePairsStillReportsANewPair(t *testing.T) {
	var reports droppedUplinkReports
	stations := uint64(maxDroppedUplinkPairs / maxDroppedUplinkPairsPerStation)
	for station := uint64(1); station <= stations; station++ {
		for ep := uint64(0); ep < maxDroppedUplinkPairsPerStation; ep++ {
			reports.note(droppedUplinkKey{station, ep}, droppedTestTenant, droppedTestStart)
			reports.note(droppedUplinkKey{station, ep}, droppedTestTenant, droppedTestStart.Add(time.Minute))
		}
	}
	require.Equal(t, maxDroppedUplinkPairs, reports.pairs)

	newcomer := droppedUplinkKey{99, 1}
	outcome := reports.note(newcomer, droppedTestTenant, droppedTestStart.Add(droppedUplinkReportWindow+time.Minute))
	assert.Equal(t, 1, reportFor(t, outcome, newcomer).count, "pairs whose last report aged out make room for a new pair")
	require.Len(t, outcome.reports, 2, "the evicted pair's pending drops leave in its final report")
	for _, report := range outcome.reports {
		if report.key != newcomer {
			assert.Positive(t, report.count)
		}
	}
	assert.Nil(t, outcome.discarded)
	assert.Equal(t, maxDroppedUplinkPairs, reports.pairs)
}

func TestOneFloodingStationNeitherFillsTheTableNorBlocksAnother(t *testing.T) {
	var reports droppedUplinkReports
	for ep := uint64(0); ep < 5000; ep++ {
		reports.note(droppedUplinkKey{1, ep}, droppedTestTenant, droppedTestStart)
	}
	assert.Len(t, reports.stations[1].pairs, maxDroppedUplinkPairsPerStation)
	assert.Equal(t, maxDroppedUplinkPairsPerStation, reports.pairs)

	other := droppedUplinkKey{2, 7}
	assert.Equal(t, 1, reportFor(t, reports.note(other, droppedTestTenant, droppedTestStart), other).count,
		"another station still reports its first dropped uplink")
}

func TestManyFloodingStationsKeepTheTableBoundedAndOpenToANewStation(t *testing.T) {
	var reports droppedUplinkReports
	for station := uint64(1); station <= 20; station++ {
		for ep := uint64(0); ep < maxDroppedUplinkPairsPerStation+50; ep++ {
			reports.note(droppedUplinkKey{station, ep}, droppedTestTenant, droppedTestStart)
		}
	}
	assert.Equal(t, maxDroppedUplinkPairs, reports.pairs)
	for _, station := range reports.stations {
		assert.LessOrEqual(t, len(station.pairs), maxDroppedUplinkPairsPerStation)
	}
	newcomer := droppedUplinkKey{99, 1}
	assert.Equal(t, 1, reportFor(t, reports.note(newcomer, droppedTestTenant, droppedTestStart), newcomer).count)
	assert.Equal(t, maxDroppedUplinkPairs, reports.pairs)
}

func TestStationEventVolumePerWindowIsBoundedAndHeldBackDropsCarry(t *testing.T) {
	var reports droppedUplinkReports
	emitted := 0
	for ep := uint64(0); ep < 4*maxDroppedUplinkEventsPerStation; ep++ {
		emitted += len(reports.note(droppedUplinkKey{1, ep}, droppedTestTenant, droppedTestStart).reports)
	}
	assert.Equal(t, maxDroppedUplinkEventsPerStation, emitted)

	held := droppedUplinkKey{1, 150}
	for i := 1; i <= 2; i++ {
		assert.Empty(t, reports.note(held, droppedTestTenant, droppedTestStart.Add(time.Duration(i)*time.Minute)).reports)
	}
	later := droppedTestStart.Add(droppedUplinkReportWindow)
	report := reportFor(t, reports.note(held, droppedTestTenant, later), held)
	assert.Equal(t, 4, report.count, "drops the budget held back reach the pair's next report")
	assert.Equal(t, droppedTestStart, report.firstSeen)
	assert.Equal(t, later, report.lastSeen)

	other := droppedUplinkKey{2, 1}
	assert.Len(t, reports.note(other, droppedTestTenant, droppedTestStart).reports, 1, "the budget is per station")
}

// fillWithPendingPairs gives the station its full share of pairs with one
// pending drop each and spends its event budget.
func fillWithPendingPairs(reports *droppedUplinkReports, bsEUI uint64, at time.Time) uint64 {
	for ep := uint64(0); ep < maxDroppedUplinkPairsPerStation; ep++ {
		reports.note(droppedUplinkKey{bsEUI, ep}, droppedTestTenant, at)
	}
	next := uint64(maxDroppedUplinkPairsPerStation)
	for i := 0; i < maxDroppedUplinkEventsPerStation; i++ {
		reports.note(droppedUplinkKey{bsEUI, next}, droppedTestTenant, at)
		next++
	}
	return next
}

func TestEvictingAPendingPairWithTheBudgetSpentNamesTheDiscardedDrops(t *testing.T) {
	var reports droppedUplinkReports
	for ep := uint64(0); ep < maxDroppedUplinkPairsPerStation; ep++ {
		reports.note(droppedUplinkKey{1, ep}, droppedTestTenant, droppedTestStart)
	}
	next := uint64(maxDroppedUplinkPairsPerStation)
	for i := 0; i < maxDroppedUplinkEventsPerStation; i++ {
		outcome := reports.note(droppedUplinkKey{1, next}, droppedTestTenant, droppedTestStart)
		require.Empty(t, outcome.discarded, "pairs with nothing pending are evicted first")
		next++
	}
	outcome := reports.note(droppedUplinkKey{1, next}, droppedTestTenant, droppedTestStart)
	require.Equal(t, []droppedUplinkDiscard{{bsEUI: 1, pairs: 1, drops: 1}}, outcome.discarded)
}

// A station spraying endpoint EUIs evicts a pending pair on every uplink; the
// discards are summed and named once per window, not once per uplink.
func TestDiscardedDropsAreNamedOncePerStationAndWindow(t *testing.T) {
	var reports droppedUplinkReports
	next := fillWithPendingPairs(&reports, 1, droppedTestStart)
	require.Len(t, reports.note(droppedUplinkKey{1, next}, droppedTestTenant, droppedTestStart).discarded, 1)
	next++

	const sprayed = 100
	for i := 0; i < sprayed; i++ {
		assert.Empty(t, reports.note(droppedUplinkKey{1, next}, droppedTestTenant, droppedTestStart.Add(time.Minute)).discarded)
		next++
	}

	later := droppedTestStart.Add(droppedUplinkReportWindow + time.Minute)
	var named []droppedUplinkDiscard
	for i := 0; i < maxDroppedUplinkPairsPerStation && len(named) == 0; i++ {
		named = reports.note(droppedUplinkKey{1, next}, droppedTestTenant, later).discarded
		next++
	}
	require.Len(t, named, 1, "the held-back discards are named in the next window")
	assert.GreaterOrEqual(t, named[0].pairs, sprayed)
	assert.Equal(t, named[0].pairs, named[0].drops)
}

// emptyStation evicts every pair of the station, as a full table does.
func emptyStation(reports *droppedUplinkReports, bsEUI uint64, at time.Time) {
	for len(reports.stations[bsEUI].pairs) > 0 {
		reports.evict(reports.stations[bsEUI], at, &droppedUplinkOutcome{})
	}
}

func TestAStationLeftWithoutPairsIsForgottenAfterItsWindows(t *testing.T) {
	var reports droppedUplinkReports
	reports.note(droppedUplinkKey{1, 1}, droppedTestTenant, droppedTestStart)
	emptyStation(&reports, 1, droppedTestStart)
	require.Zero(t, reports.pairs)

	reports.note(droppedUplinkKey{2, 1}, droppedTestTenant, droppedTestStart.Add(time.Minute))
	assert.Contains(t, reports.stations, uint64(1), "kept while its window holds its event budget")

	reports.note(droppedUplinkKey{2, 1}, droppedTestTenant, droppedTestStart.Add(droppedUplinkReportWindow))
	assert.NotContains(t, reports.stations, uint64(1))
	assert.Contains(t, reports.stations, uint64(2), "a station with pairs stays")
}

func TestAForgottenStationNamesTheDiscardsItStillHeld(t *testing.T) {
	var reports droppedUplinkReports
	next := fillWithPendingPairs(&reports, 1, droppedTestStart)
	require.Len(t, reports.note(droppedUplinkKey{1, next}, droppedTestTenant, droppedTestStart).discarded, 1)
	next++
	require.Empty(t, reports.note(droppedUplinkKey{1, next}, droppedTestTenant, droppedTestStart.Add(time.Minute)).discarded)
	for ep := range reports.stations[1].pairs {
		*reports.stations[1].pairs[ep] = droppedUplinkTally{}
	}
	emptyStation(&reports, 1, droppedTestStart.Add(time.Minute))

	outcome := reports.note(droppedUplinkKey{2, 1}, droppedTestTenant, droppedTestStart.Add(2*droppedUplinkReportWindow))
	assert.Equal(t, []droppedUplinkDiscard{{bsEUI: 1, pairs: 1, drops: 1}}, outcome.discarded)
	assert.NotContains(t, reports.stations, uint64(1))
}
