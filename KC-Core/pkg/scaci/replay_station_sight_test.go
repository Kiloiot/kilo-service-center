package scaci

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/stationview"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/mioty"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

const (
	sightForeignA = uint64(0x70B3D59CD00000F1)
	sightForeignB = uint64(0x70B3D59CD00000F2)
)

// ownsAllAsked registers every station asked about to the tenant.
type ownsAllAsked struct{}

func (ownsAllAsked) OwnedStations(_ context.Context, _ int64, euis []uint64) ([]models.OwnedStation, error) {
	owned := make([]models.OwnedStation, len(euis))
	for i, eui := range euis {
		owned[i] = models.OwnedStation{EUI: models.EUI(mioty.EUI64Bytes(eui)[0:8:8]), ID: int64(i + 1)}
	}
	return owned, nil
}

// ownsOnly registers just its stations to the tenant, or fails.
type ownsOnly struct {
	stations []uint64
	err      error
}

func (o ownsOnly) OwnedStations(_ context.Context, _ int64, euis []uint64) ([]models.OwnedStation, error) {
	if o.err != nil {
		return nil, o.err
	}
	var owned []models.OwnedStation
	for _, eui := range euis {
		for _, own := range o.stations {
			if eui == own {
				owned = append(owned, models.OwnedStation{EUI: models.EUI(mioty.EUI64Bytes(eui)[0:8:8]), ID: 1})
			}
		}
	}
	return owned, nil
}

func recordedReception(eui uint64, snr float64) map[string]interface{} {
	return map[string]interface{}{"bsEui": mioty.FormatEUI64(eui), "rxTime": float64(foreignReadingTime), "snr": snr, "rssi": -80.0}
}

func replayWithOwnership(t *testing.T, owners ownsOnly, recorded ...interface{}) ([]BaseStationReception, error) {
	t.Helper()
	server, session := precisionServer(&operationLogCapture{})
	server.stationSight = stationview.NewDirectory(owners)
	data := map[string]interface{}{MetadataKeyEpEui: mioty.FormatEUI64(foreignReadingEp), "userData": "", "baseStations": recorded}
	conn := &mockConn{}
	if err := server.replayULData(conn, session, &models.SCACIOperation{OpId: -1, Command: CmdULData, RequestData: data}); err != nil {
		return nil, err
	}
	var replayed ULData
	require.NoError(t, decodeResponse(conn.written, &replayed))
	return replayed.BaseStations, nil
}

// A record written before the receiver's view held only its own stations names
// other companies' stations by their real number; only the company's own go out.
func TestReplayULData_AStoredReadingNamesNoStationOfAnotherCompany(t *testing.T) {
	owners := ownsOnly{stations: []uint64{foreignReadingOwnBs}}
	cases := map[string][]interface{}{
		"own and foreign":      {recordedReception(foreignReadingOwnBs, 3), recordedReception(sightForeignA, 12)},
		"foreign first":        {recordedReception(sightForeignA, 12), recordedReception(foreignReadingOwnBs, 3)},
		"only foreign":         {recordedReception(sightForeignA, 12), recordedReception(sightForeignB, 9)},
		"foreign and stand-in": {recordedReception(stationview.StandInStation, 17), recordedReception(sightForeignA, 12)},
	}
	for name, recorded := range cases {
		t.Run(name, func(t *testing.T) {
			receptions, err := replayWithOwnership(t, owners, recorded...)

			require.NoError(t, err)
			for _, reception := range receptions {
				assert.Equal(t, foreignReadingOwnBs, reception.BsEui)
				assert.Equal(t, 3.0, reception.Snr)
			}
			assert.LessOrEqual(t, len(receptions), 1)
		})
	}
}

func TestReplayULData_AFailedStationLookupFailsTheReplay(t *testing.T) {
	_, err := replayWithOwnership(t, ownsOnly{err: errors.New("directory down")}, recordedReception(sightForeignA, 12))

	require.Error(t, err)
}

func TestReplayDLDataResult_AForeignStationIsLeftOut(t *testing.T) {
	for name, tc := range map[string]struct {
		station uint64
		shown   uint64
	}{"own station": {foreignReadingOwnBs, foreignReadingOwnBs}, "foreign station": {sightForeignA, stationview.StandInStation}} {
		t.Run(name, func(t *testing.T) {
			server, session := precisionServer(&operationLogCapture{})
			server.stationSight = stationview.NewDirectory(ownsOnly{stations: []uint64{foreignReadingOwnBs}})
			data := map[string]interface{}{MetadataKeyEpEui: mioty.FormatEUI64(foreignReadingEp), "queId": "1", "result": "sent", "txTime": float64(1700000000000000000), "packetCnt": float64(3), "bsEui": mioty.FormatEUI64(tc.station)}
			conn := &mockConn{}

			require.NoError(t, server.replayDLDataResult(conn, session, &models.SCACIOperation{OpId: -1, Command: CmdDLDataResult, RequestData: data}))

			var sent DLDataResult
			require.NoError(t, decodeResponse(conn.written, &sent))
			require.NotNil(t, sent.BsEui)
			assert.Equal(t, tc.shown, *sent.BsEui)
		})
	}
}
