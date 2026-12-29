package postgres

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/mioty"
	"github.com/Kiloiot/kilo-service-center/pkg/logger"
	"github.com/Kiloiot/kilo-service-center/pkg/testutil"
)

const (
	ownSignalOwnRssi     = -100.0
	ownSignalOwnSnr      = 5.0
	ownSignalForeignRssi = -60.0
	ownSignalForeignSnr  = 20.0
	ownSignalBothHeard   = uint32(21)
	ownSignalForeignOnly = uint32(22)
	ownSignalOwnOnly     = uint32(23)
)

func ownSignalHeardBy(t *testing.T, f *uplinkStoreFixture, packetCnt uint32, rxTime int64, bsEui uint64, rssi, snr float64) {
	t.Helper()
	req := uplinkRequest(uplinkStoreTenantA, uplinkStoreEpEui, bsEui, packetCnt, []byte{byte(packetCnt)})
	withReceptionTime(req, rxTime)
	req.Message.RSSI, req.Message.SNR = rssi, snr
	req.Message.BaseStations[0].Rssi, req.Message.BaseStations[0].Snr = rssi, snr
	_, err := f.store.Persist(testutil.TestContext(), req)
	require.NoError(t, err)
}

// ownSignalFixture stores one uplink both stations heard (the foreign one
// first), one only the own station heard and, newest, one only the foreign station heard.
func ownSignalFixture(t *testing.T) (*uplinkStoreFixture, *MessageAnalyticsRepository, *MessageRepository) {
	t.Helper()
	f := newUplinkStoreFixture(t)
	duplicateViewStation(t, f, uplinkStoreBsEuiOne, uplinkStoreTenantA, "own")
	duplicateViewStation(t, f, uplinkStoreBsEuiTwo, uplinkStoreTenantB, "foreign")
	now := time.Now().UnixNano()
	ownSignalHeardBy(t, f, ownSignalBothHeard, now, uplinkStoreBsEuiTwo, ownSignalForeignRssi, ownSignalForeignSnr)
	ownSignalHeardBy(t, f, ownSignalBothHeard, now, uplinkStoreBsEuiOne, ownSignalOwnRssi, ownSignalOwnSnr)
	ownSignalHeardBy(t, f, ownSignalOwnOnly, now+1, uplinkStoreBsEuiOne, ownSignalOwnRssi, ownSignalOwnSnr)
	ownSignalHeardBy(t, f, ownSignalForeignOnly, now+2, uplinkStoreBsEuiTwo, ownSignalForeignRssi, ownSignalForeignSnr)
	// Storing within one statement stamps every row alike; arrival order is what the tests read.
	for packetCnt, offset := range map[uint32]int{ownSignalBothHeard: 0, ownSignalOwnOnly: 1, ownSignalForeignOnly: 2} {
		_, err := f.db.Exec("UPDATE messages SET received_at = NOW() + make_interval(secs => $1) WHERE packet_cnt = $2", offset, packetCnt)
		require.NoError(t, err)
	}
	return f, NewMessageAnalyticsRepository(f.db), NewMessageRepository(f.db, f.store.clock, logger.Get())
}

func ownSignalWindow() (time.Time, time.Time) {
	return time.Now().Add(-time.Hour), time.Now().Add(time.Hour)
}

func TestMessageAnalytics_SignalFiguresCountOnlyTheTenantsOwnReceptions(t *testing.T) {
	_, analytics, _ := ownSignalFixture(t)
	start, end := ownSignalWindow()

	own, err := analytics.GetSignalQualityStats(testutil.TestContext(), uplinkStoreTenantA, start, end)
	require.NoError(t, err)
	assert.InDelta(t, ownSignalOwnRssi, own.AvgRSSI, 0.001, "an uplink only a foreign station heard adds no signal")
	assert.InDelta(t, ownSignalOwnRssi, own.MinRSSI, 0.001)
	assert.InDelta(t, ownSignalOwnRssi, own.MaxRSSI, 0.001)
	assert.InDelta(t, ownSignalOwnSnr, own.AvgSNR, 0.001)
	assert.InDelta(t, ownSignalOwnRssi, own.MedianRSSI, 0.001)

	overview, err := analytics.GetAnalyticsOverview(testutil.TestContext(), uplinkStoreTenantA, start, end)
	require.NoError(t, err)
	require.NotNil(t, overview.AvgRSSI)
	assert.InDelta(t, ownSignalOwnRssi, *overview.AvgRSSI, 0.001)
	assert.EqualValues(t, 3, overview.TotalMessages, "the readings themselves are all counted")
}

func TestMessageAnalytics_AnAdministratorsSignalFiguresCountEveryPrimaryReception(t *testing.T) {
	_, analytics, _ := ownSignalFixture(t)
	start, end := ownSignalWindow()

	all, err := analytics.GetSignalQualityStats(mioty.WithEveryReception(testutil.TestContext()), uplinkStoreTenantA, start, end)
	require.NoError(t, err)
	assert.Greater(t, all.MaxRSSI, ownSignalOwnRssi, "the foreign station's stronger reception is counted for the administrator")
}

func TestMessageAnalytics_EndpointStatsAverageOnlyTheTenantsOwnSignal(t *testing.T) {
	_, analytics, _ := ownSignalFixture(t)
	since := time.Now().Add(-time.Hour)

	stats, err := analytics.GetMessageStatsByEndpointSince(testutil.TestContext(), uplinkStoreEpEui, uplinkStoreTenantA, since)
	require.NoError(t, err)
	assert.InDelta(t, ownSignalOwnRssi, stats.AvgRSSI, 0.001)
	assert.InDelta(t, ownSignalOwnSnr, stats.AvgSNR, 0.001)
}

var latestAsked = []uint64{uplinkStoreEpEui}

func TestMessageRepository_LatestUplinkPerEndpointSkipsReadingsNoOwnStationHeard(t *testing.T) {
	_, _, repo := ownSignalFixture(t)
	tenant := uplinkStoreTenantA

	own, err := repo.LatestUplinkPerEndpoint(testutil.TestContext(), tenant, true, latestAsked)
	require.NoError(t, err)
	require.Contains(t, own, uplinkStoreEpEui)
	assert.Equal(t, ownSignalOwnOnly, own[uplinkStoreEpEui].PacketCnt, "the newest reading an own station heard, not the newest of all")

	all, err := repo.LatestUplinkPerEndpoint(testutil.TestContext(), tenant, false, latestAsked)
	require.NoError(t, err)
	assert.Equal(t, ownSignalForeignOnly, all[uplinkStoreEpEui].PacketCnt)

	nothing, err := repo.LatestUplinkPerEndpoint(testutil.TestContext(), tenant, true, nil)
	require.NoError(t, err)
	assert.Empty(t, nothing)
}

func TestMessageRepository_LatestUplinkPerEndpointStartsAtTheRegistration(t *testing.T) {
	f, _, repo := ownSignalFixture(t)
	register := func(createdAt time.Time) {
		_, err := f.db.Exec(`UPDATE endpoints SET created_at = $1 WHERE tenant_id = $2 AND ep_eui = $3`,
			createdAt, uplinkStoreTenantA, mioty.EUI64Bytes(uplinkStoreEpEui))
		require.NoError(t, err)
	}

	register(time.Now().Add(-time.Hour))
	current, err := repo.LatestUplinkPerEndpoint(testutil.TestContext(), uplinkStoreTenantA, true, latestAsked)
	require.NoError(t, err)
	assert.Contains(t, current, uplinkStoreEpEui)

	register(time.Now().Add(time.Hour))
	registeredAgain, err := repo.LatestUplinkPerEndpoint(testutil.TestContext(), uplinkStoreTenantA, true, latestAsked)
	require.NoError(t, err)
	assert.Empty(t, registeredAgain, "readings of an earlier registration of the same endpoint are not its last signal")

	removed, err := repo.LatestUplinkPerEndpoint(testutil.TestContext(), uplinkStoreTenantA, false, []uint64{0x70B3D5677099FFFF})
	require.NoError(t, err)
	assert.Empty(t, removed, "an endpoint the tenant has not registered has no last signal")
}

// addForeignReadings stores count newer readings only the foreign station heard.
func addForeignReadings(t *testing.T, f *uplinkStoreFixture, count int) {
	t.Helper()
	_, err := f.db.Exec(`
		INSERT INTO messages (id, tenant_id, owner_tenant_id, command_type, op_id, ep_eui, bs_eui,
			rx_time, packet_cnt, snr, rssi, dl_open, response_exp, dl_ack, received_at)
		SELECT gen_random_uuid(), $1, $1, $2, 1, $3, $4, $5::bigint + i, 1000 + i, 1, -50, false, false, false,
			NOW() + interval '1 hour' + i * interval '1 millisecond'
		FROM generate_series(1, $6::int) AS i`,
		uplinkStoreTenantA, mioty.CmdULData, mioty.EUI64Bytes(uplinkStoreEpEui), mioty.EUI64Bytes(uplinkStoreBsEuiTwo),
		time.Now().UnixNano(), count)
	require.NoError(t, err)
}

func TestMessageRepository_LatestUplinkPerEndpointLooksOnlyAtTheNewestThousandReadings(t *testing.T) {
	f, _, repo := ownSignalFixture(t)
	// The fixture's own newest reading is a foreign one, so with these the reading asked for is the thousandth.
	addForeignReadings(t, f, latestReadingsLookedAt-2)

	within, err := repo.LatestUplinkPerEndpoint(testutil.TestContext(), uplinkStoreTenantA, true, latestAsked)
	require.NoError(t, err)
	require.Contains(t, within, uplinkStoreEpEui)
	assert.Equal(t, ownSignalOwnOnly, within[uplinkStoreEpEui].PacketCnt, "an own reading inside the newest thousand is found")

	addForeignReadings(t, f, 1)
	beyond, err := repo.LatestUplinkPerEndpoint(testutil.TestContext(), uplinkStoreTenantA, true, latestAsked)
	require.NoError(t, err)
	assert.Empty(t, beyond, "an endpoint only foreign stations heard lately does not walk its history")
}

func TestMessageRepository_LatestUplinkPerEndpointReadsThroughTheEndpointIndex(t *testing.T) {
	f, _, _ := ownSignalFixture(t)
	addForeignReadings(t, f, 50)
	query, args := latestUplinkQuery(uplinkStoreTenantA, true, latestAsked)

	conn, err := f.db.Connx(testutil.TestContext())
	require.NoError(t, err)
	defer func() { assert.NoError(t, conn.Close()) }()
	_, err = conn.ExecContext(testutil.TestContext(), "SET enable_seqscan = off")
	require.NoError(t, err)
	var plan []string
	require.NoError(t, conn.SelectContext(testutil.TestContext(), &plan, "EXPLAIN "+query, args...))

	assert.Contains(t, strings.Join(plan, "\n"), "idx_messages_endpoint_received",
		"one descent of the endpoint's newest-first index per endpoint, not a read of every reading")
}

func TestMessageAnalytics_SignalPerStationCountsEachOwnStationsOwnReception(t *testing.T) {
	_, analytics, _ := ownSignalFixture(t)
	start, end := ownSignalWindow()

	own, err := analytics.GetSignalQualityByBaseStation(testutil.TestContext(), uplinkStoreTenantA, start, end)
	require.NoError(t, err)
	require.Len(t, own, 1, "a station of another company is not a row")
	assert.Equal(t, uplinkStoreBsEuiOne, own[0].BsEui)
	assert.EqualValues(t, 2, own[0].MessageCount, "the uplink it heard behind a foreign primary counts for it")
	assert.InDelta(t, ownSignalOwnRssi, own[0].AvgRSSI, 0.001)

	all, err := analytics.GetSignalQualityByBaseStation(mioty.WithEveryReception(testutil.TestContext()), uplinkStoreTenantA, start, end)
	require.NoError(t, err)
	assert.Len(t, all, 2, "an administrator sees every primary station")
}
