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

// heardAcrossTheNetwork is first heard by another tenant's station, then by the tenant's own.
func heardAcrossTheNetwork(id uuid.UUID) *mioty.ULDataMessage {
	msg := newStoredMessage(id, uuid.NewString())
	msg.BsEui, msg.SNR, msg.RSSI = otherStation, 12, -70
	msg.BaseStations = []mioty.BaseStationReception{
		{BsEui: otherStation, RxTime: 1, Snr: 12, Rssi: -70},
		{BsEui: ownStation, RxTime: 1, Snr: 4, Rssi: -99},
	}
	return msg
}

// sharedNetworkWorker delivers the uplink on SCACI and MQTT under owners.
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
	assert.Equal(t, []uint64{ownStation}, receptionStations(f.scaci.msgs[0]), "a reception of another company's station is dropped")
	assert.Equal(t, 4.0, f.scaci.msgs[0].SNR, "the own reception's signal stands in for the other station's")
	require.Len(t, f.mqtt.msgs, 1)
	assert.Equal(t, ownStation, f.mqtt.msgs[0].BsEui, "the tenant's own reception takes the other station's place")
	assert.Equal(t, []uint64{ownStation}, receptionStations(f.mqtt.msgs[0]))
	assert.Equal(t, otherStation, stored.BsEui, "the stored uplink is untouched")
	assert.Len(t, f.outbox.delivered, 2)
}

func TestWorker_AnUplinkHeardOnlyByAnotherTenantsStationStillArrives(t *testing.T) {
	stored := heardAcrossTheNetwork(uuid.New())
	stored.BaseStations = stored.BaseStations[:1]
	f := sharedNetworkWorker(t, stored, stationtest.Owners{workerTestTenantID: {ownStation}})

	require.Len(t, f.scaci.msgs, 1)
	assert.Empty(t, receptionStations(f.scaci.msgs[0]), "no own station heard it: an empty station list")
	assert.NotNil(t, f.scaci.msgs[0].BaseStations, "the list is empty, not missing")
	assert.Equal(t, stationview.StandInStation, f.scaci.msgs[0].BsEui)
	assert.Zero(t, f.scaci.msgs[0].SNR)
	assert.Zero(t, f.scaci.msgs[0].RSSI)
	require.Len(t, f.mqtt.msgs, 1)
	assert.Equal(t, stationview.NoStation, f.mqtt.msgs[0].BsEui)
	assert.Zero(t, f.mqtt.msgs[0].SNR)
	assert.Zero(t, f.mqtt.msgs[0].RSSI)
}

// unreachableOwners cannot tell which stations a tenant registered.
type unreachableOwners struct{}

func (unreachableOwners) OwnedStations(context.Context, int64, []uint64) ([]models.OwnedStation, error) {
	return nil, errors.New("station registry unreachable")
}

func TestWorker_HoldsAnUplinkWhileTheStationsCannotBeFound(t *testing.T) {
	f := sharedNetworkWorker(t, heardAcrossTheNetwork(uuid.New()), unreachableOwners{})

	assert.Empty(t, f.scaci.msgs)
	assert.Empty(t, f.mqtt.msgs)
	assert.Empty(t, f.outbox.delivered)
	assert.Len(t, f.outbox.rescheduled, 2, "both rows wait for their next attempt")
}
