package postgres

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
	"github.com/Kiloiot/kilo-service-center/pkg/logger"
	"github.com/Kiloiot/kilo-service-center/pkg/testutil"
)

const relayStation = uint64(0x70B3D59CD0009999)

func (f *transmissionFixture) relayed(number uint32, data string, rxOffset int64) *models.UplinkCopy {
	received := f.copyFrom(0, 77, number, data)
	received.StationSessionID, received.IsOwnStation = 0, false
	received.Message.BsEui, received.Message.RxTime = relayStation, received.Message.RxTime+rxOffset
	return received
}

func TestARelayedAndADirectCopyAreOneReadingInEitherOrder(t *testing.T) {
	for name, relayedFirst := range map[string]bool{"relayed first": true, "direct first": false} {
		t.Run(name, func(t *testing.T) {
			f := newTransmissionFixture(t)
			f.store = NewUplinkTransmissionStore(f.db, f.clock, logger.Get(), models.ArrivalOrder{})
			ctx := testutil.TestContext()
			copies := []*models.UplinkCopy{f.relayed(12, "aa", 5), f.copyFrom(0, 1, 12, "aa")}
			if !relayedFirst {
				copies[0], copies[1] = copies[1], copies[0]
			}

			first, err := f.store.Arrive(ctx, copies[0], nil)
			require.NoError(t, err)
			second, err := f.store.Arrive(ctx, copies[1], nil)
			require.NoError(t, err)

			assert.Equal(t, first.ReadingID, second.ReadingID)
			assert.Equal(t, 1, f.count(t, `SELECT count(*) FROM uplink_transmissions`))
			assert.Equal(t, 2, f.count(t, `SELECT count(*) FROM uplink_candidates`))
			assert.Equal(t, 1, f.count(t, `SELECT count(*) FROM uplink_candidates WHERE station_session_id IS NULL AND NOT is_own_station`))
			assert.Equal(t, 1, f.count(t, `SELECT count(*) FROM station_operation_results`), "a relayed copy has no station answer")
		})
	}
}

func TestARepeatedRelayAddsNothing(t *testing.T) {
	f := newTransmissionFixture(t)
	f.store = NewUplinkTransmissionStore(f.db, f.clock, logger.Get(), models.ArrivalOrder{})
	ctx := testutil.TestContext()
	first, err := f.store.Arrive(ctx, f.relayed(12, "aa", 0), nil)
	require.NoError(t, err)

	again, err := f.store.Arrive(ctx, f.relayed(12, "aa", 0), nil)

	require.NoError(t, err)
	assert.Equal(t, first.ReadingID, again.ReadingID)
	assert.Equal(t, 1, f.count(t, `SELECT count(*) FROM uplink_candidates`))
	assert.Zero(t, f.count(t, `SELECT count(*) FROM station_operation_results`))
}

func TestAnOpenReadingIsFoundByTheEndpointId(t *testing.T) {
	f := newTransmissionFixture(t)
	ctx := testutil.TestContext()

	before, err := f.store.HasOpenReadingOfEndpoint(ctx, transmissionTenant, f.endpointID)
	require.NoError(t, err)
	_, err = f.store.Arrive(ctx, f.copyFrom(0, 1, 12, "aa"), nil)
	require.NoError(t, err)
	during, err := f.store.HasOpenReadingOfEndpoint(ctx, transmissionTenant, f.endpointID)
	require.NoError(t, err)
	other, err := f.store.HasOpenReadingOfEndpoint(ctx, transmissionTenant, f.endpointID+1)
	require.NoError(t, err)

	assert.False(t, before)
	assert.True(t, during)
	assert.False(t, other)
}
