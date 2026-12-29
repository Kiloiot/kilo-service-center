package postgres

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/mioty"
	"github.com/Kiloiot/kilo-service-center/pkg/logger"
	"github.com/Kiloiot/kilo-service-center/pkg/testutil"
)

const clockError = 5 * time.Second

// Station clocks run five seconds fast and slow; the reading listed first is
// the one KiloCenter received first-latest, whichever station heard it.
func TestMessageRepository_ReadingsListByFirstArrivalWhateverTheStationClocks(t *testing.T) {
	const (
		fastClockReading = uint32(11)
		slowClockReading = uint32(12)
		foreignOnly      = uint32(13)
		everyReading     = 10
	)
	f := newUplinkStoreFixture(t)
	duplicateViewStation(t, f, uplinkStoreBsEuiOne, uplinkStoreTenantA, "own")
	duplicateViewStation(t, f, uplinkStoreBsEuiTwo, uplinkStoreTenantB, "foreign")
	station := time.Now().UnixNano()
	ownSignalHeardBy(t, f, fastClockReading, station, uplinkStoreBsEuiOne, -90, 5)
	ownSignalHeardBy(t, f, slowClockReading, station, uplinkStoreBsEuiOne, -90, 5)
	ownSignalHeardBy(t, f, foreignOnly, station, uplinkStoreBsEuiTwo, -70, 9)
	arrivals := map[uint32]struct {
		stationClock time.Duration
		arrived      int
	}{
		fastClockReading: {clockError, 0},
		slowClockReading: {-clockError, 1},
		foreignOnly:      {clockError, 2},
	}
	for packetCnt, at := range arrivals {
		_, err := f.db.Exec("UPDATE messages SET rx_time = $1, received_at = NOW() + make_interval(secs => $2) WHERE packet_cnt = $3",
			station+at.stationClock.Nanoseconds(), at.arrived, packetCnt)
		require.NoError(t, err)
	}
	repo := NewMessageRepository(f.db, f.store.clock, logger.Get())
	epEui := uplinkStoreEpEui

	listed, _, err := repo.ListULDataMessages(testutil.TestContext(), mioty.ULDataMessageFilter{TenantID: uplinkStoreTenantA, EpEui: &epEui, Limit: everyReading})

	require.NoError(t, err)
	var order []uint32
	for _, msg := range listed {
		order = append(order, msg.PacketCnt)
	}
	assert.Equal(t, []uint32{foreignOnly, slowClockReading, fastClockReading}, order, "the newest by first arrival stays newest")
}
