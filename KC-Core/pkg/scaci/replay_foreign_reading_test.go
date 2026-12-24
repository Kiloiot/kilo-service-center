package scaci

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/stationview"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/testutil"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/mioty"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

const (
	foreignReadingEp       = uint64(0x70B3D59CD00009E7)
	foreignReadingOwnBs    = uint64(0x70B3D59CD00009E6)
	foreignReadingTime     = int64(1_700_000_000_000_000_000)
	foreignReadingStandSnr = 17.5
)

func replayedReceptions(t *testing.T, recorded interface{}, withList bool) []BaseStationReception {
	t.Helper()
	server, session := precisionServer(&operationLogCapture{})
	data := map[string]interface{}{MetadataKeyEpEui: mioty.FormatEUI64(foreignReadingEp), "userData": ""}
	if withList {
		data["baseStations"] = recorded
	}
	conn := &mockConn{}
	require.NoError(t, server.replayULData(conn, session, &models.SCACIOperation{OpId: -1, Command: CmdULData, RequestData: data}))
	var wire map[string]interface{}
	require.NoError(t, decodeResponse(conn.written, &wire))
	list, present := wire["baseStations"].([]interface{})
	require.True(t, present, "the list is on the wire and not null: %v", wire["baseStations"])
	var replayed ULData
	require.NoError(t, decodeResponse(conn.written, &replayed))
	assert.Len(t, replayed.BaseStations, len(list))
	return replayed.BaseStations
}

func TestReplayULData_AnEmptyMissingNullOrMalformedListGoesOutEmpty(t *testing.T) {
	cases := map[string]struct {
		recorded interface{}
		withList bool
	}{
		"empty":                        {recorded: []interface{}{}, withList: true},
		"missing":                      {withList: false},
		"null":                         {recorded: nil, withList: true},
		"not a list":                   {recorded: "oops", withList: true},
		"entries that are not objects": {recorded: []interface{}{"x", 7, nil}, withList: true},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			assert.Empty(t, replayedReceptions(t, tc.recorded, tc.withList))
		})
	}
}

// A queue recorded before the receiver's view held only its own stations may
// hold a stand-in entry with another company's signal; it is not reissued.
func TestReplayULData_AStandInReceptionOfAnOlderRecordIsNotReissued(t *testing.T) {
	recorded := []interface{}{
		map[string]interface{}{"bsEui": mioty.FormatEUI64(stationview.StandInStation), "rxTime": float64(foreignReadingTime), "snr": foreignReadingStandSnr, "rssi": -60.0},
		map[string]interface{}{"bsEui": mioty.FormatEUI64(foreignReadingOwnBs), "rxTime": float64(foreignReadingTime), "snr": 3.0, "rssi": -95.0},
	}

	receptions := replayedReceptions(t, recorded, true)

	require.Len(t, receptions, 1)
	assert.Equal(t, foreignReadingOwnBs, receptions[0].BsEui)
}

// A reading only another company's station heard, then one the company's own
// station heard, then the old retry of the first: each keeps its own list.
func TestBroadcastULData_ForeignOnlyThenOwnThenAnOldRetryKeepTheirOwnLists(t *testing.T) {
	repo := &operationLogCapture{}
	server, _ := precisionServer(repo)
	foreign := &mioty.ULDataMessage{ID: broadcastULDataTestMessageID, EpEui: foreignReadingEp, PacketCnt: 1, UserData: []byte{1},
		BsEui: stationview.StandInStation, ReceptionHidden: true, BaseStations: []mioty.BaseStationReception{}}
	own := &mioty.ULDataMessage{ID: "8c1f2a3e-0000-4000-8000-000000000002", EpEui: foreignReadingEp, PacketCnt: 2, UserData: []byte{2},
		BaseStations: []mioty.BaseStationReception{{BsEui: foreignReadingOwnBs, RxTime: foreignReadingTime, Snr: 3, Rssi: -95}}}

	require.NoError(t, server.BroadcastULData(testutil.TestContext(), precisionTenant, foreign))
	require.NoError(t, server.BroadcastULData(testutil.TestContext(), precisionTenant, own))
	require.NoError(t, server.BroadcastULData(testutil.TestContext(), precisionTenant, foreign))

	require.GreaterOrEqual(t, len(repo.recorded), 2)
	first, second := repo.recorded[0].requestData["baseStations"], repo.recorded[1].requestData["baseStations"]
	assert.Empty(t, first)
	assert.NotNil(t, first, "recorded as an empty list, not null")
	assert.Len(t, second, 1)
}
