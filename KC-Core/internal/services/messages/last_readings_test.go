package messages

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Kiloiot/kilo-service-center/KC-Core/internal/testsupport/stationtest"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/authz"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/testutil"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/mioty"
)

const (
	lastTenant     = int64(1)
	lastOtherTen   = int64(2)
	lastOwnStation = uint64(0x70B3D59CD0000011)
	lastForeignBS  = uint64(0x70B3D59CD0000022)
	lastEndpoint   = uint64(0x70B3D56770111505)
	lastOwnRssi    = -101.0
	lastForeignRs  = -55.0
)

// newestStore answers the newest uplink of the endpoints and records the filter it was asked with.
type newestStore struct {
	reading *mioty.ULDataMessage
	ownOnly bool
	calls   int
	asked   []uint64
}

func (n *newestStore) LatestUplinkPerEndpoint(_ context.Context, _ int64, ownOnly bool, epEuis []uint64) (map[uint64]*mioty.ULDataMessage, error) {
	n.ownOnly, n.asked = ownOnly, epEuis
	n.calls++
	if n.reading == nil {
		return map[uint64]*mioty.ULDataMessage{}, nil
	}
	return map[uint64]*mioty.ULDataMessage{lastEndpoint: n.reading}, nil
}

func lastReadingsFor(store *newestStore) *LastReadings {
	owners := stationtest.Owners{lastTenant: {lastOwnStation}, lastOtherTen: {lastForeignBS}}
	return NewLastReadings(store, stationtest.Directory(owners))
}

func heardByBoth(arrived time.Time) *mioty.ULDataMessage {
	return &mioty.ULDataMessage{
		EpEui: lastEndpoint, BsEui: lastForeignBS, RSSI: lastForeignRs, ReceivedAt: arrived,
		BaseStations: []mioty.BaseStationReception{
			{BsEui: lastForeignBS, Rssi: lastForeignRs, Snr: 20},
			{BsEui: lastOwnStation, Rssi: lastOwnRssi, Snr: 3},
		},
	}
}

func TestLastReadings_TheOwnSignalComesWithTheReadingsOwnDate(t *testing.T) {
	arrived := time.Date(2026, 12, 2, 9, 0, 0, 0, time.UTC)
	store := &newestStore{reading: heardByBoth(arrived)}

	got, err := lastReadingsFor(store).LatestReadings(testutil.TestContextWithTenant(lastTenant), lastTenant, []uint64{lastEndpoint})

	require.NoError(t, err)
	reading := got[lastEndpoint]
	require.NotNil(t, reading)
	assert.Equal(t, lastOwnRssi, reading.RSSI, "a foreign station's stronger signal is not shown")
	assert.True(t, arrived.Equal(reading.ReceivedAt))
	assert.True(t, store.ownOnly, "only readings an own station heard are asked for")
}

func TestLastReadings_ReadingNoOwnStationHeardShowsNothing(t *testing.T) {
	foreignOnly := &mioty.ULDataMessage{
		EpEui: lastEndpoint, BsEui: lastForeignBS, RSSI: lastForeignRs,
		BaseStations: []mioty.BaseStationReception{{BsEui: lastForeignBS, Rssi: lastForeignRs}},
	}

	got, err := lastReadingsFor(&newestStore{reading: foreignOnly}).LatestReadings(testutil.TestContextWithTenant(lastTenant), lastTenant, []uint64{lastEndpoint})

	require.NoError(t, err)
	assert.Empty(t, got, "no station, no signal and no date")
}

func TestLastReadings_ARealZeroSignalStaysZero(t *testing.T) {
	zero := &mioty.ULDataMessage{
		EpEui: lastEndpoint, BsEui: lastOwnStation, RSSI: 0, SNR: 0,
		BaseStations: []mioty.BaseStationReception{{BsEui: lastOwnStation}},
	}

	got, err := lastReadingsFor(&newestStore{reading: zero}).LatestReadings(testutil.TestContextWithTenant(lastTenant), lastTenant, []uint64{lastEndpoint})

	require.NoError(t, err)
	require.Contains(t, got, lastEndpoint)
	assert.Zero(t, got[lastEndpoint].RSSI)
}

func TestLastReadings_AnAdministratorSeesTheNewestReadingOfAnyStation(t *testing.T) {
	store := &newestStore{reading: heardByBoth(time.Unix(5, 0))}
	ctx := authz.WithRoles(testutil.TestContextWithTenant(lastTenant), authz.Roles{Admin: true})

	got, err := lastReadingsFor(store).LatestReadings(ctx, lastTenant, []uint64{lastEndpoint})

	require.NoError(t, err)
	assert.False(t, store.ownOnly)
	assert.Equal(t, lastForeignRs, got[lastEndpoint].RSSI)
}

func TestLastReadings_APageOfEndpointsIsOneStatement(t *testing.T) {
	store := &newestStore{reading: heardByBoth(time.Unix(5, 0))}
	page := make([]uint64, 200)
	for i := range page {
		page[i] = lastEndpoint + uint64(i)
	}

	_, err := lastReadingsFor(store).LatestReadings(testutil.TestContextWithTenant(lastTenant), lastTenant, page)

	require.NoError(t, err)
	assert.Equal(t, 1, store.calls, "the registration start is read inside the one statement, not once per endpoint")
	assert.Equal(t, page, store.asked)
}
