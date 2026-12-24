package scaci_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/scaci"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/stationview"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/testutil"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/mioty"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

func foreignOnlyReading(packetCnt uint32) *mioty.ULDataMessage {
	reading := offlineUplink(packetCnt)
	reading.BsEui, reading.RxTime, reading.SNR, reading.RSSI = stationview.StandInStation, 0, 0, 0
	reading.BaseStations = nil
	reading.ReceptionHidden = true
	return reading
}

// An application center that was offline when a reading only another
// company's station heard arrived gets it on resume with an empty list of
// receptions, and an own reading after it still carries its station.
func TestSCACIServer_ResumedSessionGetsAForeignOnlyReadingWithAnEmptyReceptionList(t *testing.T) {
	h := newSCACIHarness(t, scaci.Config{})
	snAcUUID := harnessUUID(harnessUUIDFirst)
	first := h.dial(t)
	first.connect(snAcUUID)
	h.waitForStatus(t, snAcUUID, models.SCACISessionStatusActive)
	h.loseConnection(t, first, snAcUUID)

	require.NoError(t, h.server.BroadcastULData(testutil.TestContext(), harnessTenant, foreignOnlyReading(offlineFirstPacketCnt)))
	require.NoError(t, h.server.BroadcastULData(testutil.TestContext(), harnessTenant, offlineUplink(offlineFirstPacketCnt+1)))

	resumed := h.dial(t)
	require.Equal(t, true, resumed.resume(snAcUUID, 0, 0)["snResume"])
	foreign := resumed.expect(scaci.CmdULData)
	own := resumed.expect(scaci.CmdULData)

	receptions, present := foreign["baseStations"].([]interface{})
	require.True(t, present, "the list is present and not null: %v", foreign["baseStations"])
	assert.Empty(t, receptions)
	ownReceptions, ok := own["baseStations"].([]interface{})
	require.True(t, ok)
	require.Len(t, ownReceptions, 1)
	assert.Equal(t, int64(offlineFirstPacketCnt+1), intField(t, own, "packetCnt"))
}

// An application center that is connected gets the same empty list live.
func TestSCACIServer_ConnectedSessionGetsAForeignOnlyReadingWithAnEmptyReceptionList(t *testing.T) {
	h := newSCACIHarness(t, scaci.Config{})
	snAcUUID := harnessUUID(harnessUUIDFirst)
	client := h.dial(t)
	client.connect(snAcUUID)
	h.waitForStatus(t, snAcUUID, models.SCACISessionStatusActive)

	require.NoError(t, h.server.BroadcastULData(testutil.TestContext(), harnessTenant, foreignOnlyReading(offlineFirstPacketCnt)))

	frame := client.expect(scaci.CmdULData)
	receptions, present := frame["baseStations"].([]interface{})
	require.True(t, present, "the list is present and not null: %v", frame["baseStations"])
	assert.Empty(t, receptions)
}
