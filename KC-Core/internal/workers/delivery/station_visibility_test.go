package delivery

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Kiloiot/kilo-service-center/KC-Core/internal/testsupport/stationtest"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/stationview"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/testutil"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/mioty"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

const (
	ownStation   uint64 = 0x70B3D59CD00009E6
	otherStation uint64 = 0x70B3D59CD0000BB4
)

// heardAcrossTheNetwork is the tenant's uplink first heard by another
// tenant's station and also by its own.
func heardAcrossTheNetwork(id uuid.UUID) *mioty.ULDataMessage {
	msg := newStoredMessage(id, uuid.NewString())
	msg.BsEui, msg.SNR, msg.RSSI = otherStation, 12, -70
	msg.BaseStations = []mioty.BaseStationReception{
		{BsEui: otherStation, RxTime: 1, Snr: 12, Rssi: -70},
		{BsEui: ownStation, RxTime: 1, Snr: 4, Rssi: -99},
	}
	return msg
}

// sharedNetworkWorker delivers on both channels with only ownStation
// registered to the tenant.
func sharedNetworkWorker(t *testing.T, msg *mioty.ULDataMessage, owners stationview.Ownership) *workerFixture {
	t.Helper()
	id := uuid.MustParse(msg.ID)
	f := newWorkerFixture(t, newRow(id, models.DeliveryChannelSCACI, 0), newRow(id, models.DeliveryChannelMQTT, 0))
	f.messages.msgs[msg.ID] = msg
	f.deps.Stations = stationtest.Directory(owners)
	f.rebuild(t)
	f.worker.DrainOnce(testutil.TestContext())
	return f
}

func receptionStations(msg *mioty.ULDataMessage) []uint64 {
	var euis []uint64
	for _, reception := range msg.BaseStations {
		euis = append(euis, reception.BsEui)
	}
	return euis
}

func TestWorker_UplinksNeverNameAnotherTenantsStation(t *testing.T) {
	stored := heardAcrossTheNetwork(uuid.New())
	f := sharedNetworkWorker(t, stored, stationtest.Owners{workerTestTenantID: {ownStation}})

	require.Len(t, f.scaci.msgs, 1)
	assert.Equal(t, []uint64{stationview.StandInStation, ownStation}, receptionStations(f.scaci.msgs[0]))
	assert.Equal(t, 12.0, f.scaci.msgs[0].BaseStations[0].Snr, "the other station's signal is kept")
	require.Len(t, f.mqtt.msgs, 1)
	assert.Equal(t, ownStation, f.mqtt.msgs[0].BsEui, "the tenant's own reception takes the other station's place")
	assert.Equal(t, []uint64{stationview.NoStation, ownStation}, receptionStations(f.mqtt.msgs[0]))
	assert.Equal(t, otherStation, stored.BsEui, "the stored uplink is untouched")
	assert.Len(t, f.outbox.delivered, 2)
}

func TestWorker_AnUplinkHeardOnlyByAnotherTenantsStationStillArrives(t *testing.T) {
	stored := heardAcrossTheNetwork(uuid.New())
	stored.BaseStations = stored.BaseStations[:1]
	f := sharedNetworkWorker(t, stored, stationtest.Owners{workerTestTenantID: {ownStation}})

	require.Len(t, f.scaci.msgs, 1)
	assert.Equal(t, []uint64{stationview.StandInStation}, receptionStations(f.scaci.msgs[0]))
	assert.Equal(t, stationview.StandInStation, f.scaci.msgs[0].BsEui)
	require.Len(t, f.mqtt.msgs, 1)
	assert.Equal(t, stationview.NoStation, f.mqtt.msgs[0].BsEui)
	assert.Equal(t, 12.0, f.mqtt.msgs[0].SNR)
}

// unreachableOwners cannot tell which stations a tenant registered.
type unreachableOwners struct{}

func (unreachableOwners) OwnedStations(context.Context, int64, []uint64) ([]uint64, error) {
	return nil, errors.New("station registry unreachable")
}

func TestWorker_HoldsAnUplinkWhileTheStationsCannotBeFound(t *testing.T) {
	f := sharedNetworkWorker(t, heardAcrossTheNetwork(uuid.New()), unreachableOwners{})

	assert.Empty(t, f.scaci.msgs)
	assert.Empty(t, f.mqtt.msgs)
	assert.Empty(t, f.outbox.delivered)
	assert.Len(t, f.outbox.rescheduled, 2, "both rows wait for their next attempt")
}
