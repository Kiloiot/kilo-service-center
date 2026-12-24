package messages

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Kiloiot/kilo-service-center/KC-Core/internal/adapters/streamwake"
	"github.com/Kiloiot/kilo-service-center/KC-Core/internal/services/grpcservices"
	"github.com/Kiloiot/kilo-service-center/KC-Core/internal/testsupport/stationtest"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/logger"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/testutil"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/mioty"
)

const (
	exportTestTenant    = int64(1)
	exportTestEpEUI     = uint64(0x70B3D56770111505)
	exportTestBsEUI     = uint64(0x70B3D59CD00009E6)
	exportTestOpID      = int64(9007199254740993) // 2^53 + 1: lost as a JSON number
	exportTestRxTime    = int64(1790600960702975291)
	exportTestEqSNR     = 11.5
	exportTestProfile   = "eu1"
	exportTestMode      = "ulp"
	exportTestPacketCnt = uint32(72)
)

// exportStore returns one fully populated uplink.
type exportStore struct {
	MessageStore
}

func (exportStore) ListByBaseStation(context.Context, int64, []byte, *grpcservices.MessageFilters, int, int) ([]*mioty.ULDataMessage, int64, error) {
	eqSnr, profile, mode, duplicate := exportTestEqSNR, exportTestProfile, exportTestMode, true
	return []*mioty.ULDataMessage{{
		ID: "7", OpId: exportTestOpID, EpEui: exportTestEpEUI, BsEui: exportTestBsEUI, RxTime: exportTestRxTime,
		PacketCnt: exportTestPacketCnt, SNR: 9.25, RSSI: -101.5, EqSnr: &eqSnr, Profile: &profile, Mode: &mode,
		UserData: []byte{0x00, 0x2A}, DlOpen: true, DlAck: true, Duplicate: &duplicate,
		Subpackets: &mioty.Subpackets{SNR: []float64{9}, RSSI: []float64{-101}, Frequency: []int64{868180000}},
	}}, 1, nil
}

func exportOf(t *testing.T, format string) []byte {
	t.Helper()
	svc := New(exportStore{}, nil, stationtest.Directory(stationtest.Everyone{}), testPollInterval, testOverlap, streamwake.NewSignal(), testBatchSize, logger.NewNop())
	out, err := svc.ExportBaseStationMessages(testutil.TestContext(), exportTestTenant, mioty.EUI64Bytes(exportTestBsEUI), nil, format)
	require.NoError(t, err)
	return out
}

// 64-bit identifiers and the nanosecond reception time survive JSON parsing
// as strings; EUIs and payloads read as the CSV and the web interface show them.
func TestExport_JSONCarriesExactIdentifiers(t *testing.T) {
	var rows []map[string]any
	decoder := json.NewDecoder(bytes.NewReader(exportOf(t, ExportFormatJSON)))
	decoder.UseNumber()
	require.NoError(t, decoder.Decode(&rows))
	require.Len(t, rows, 1)
	row := rows[0]

	assert.Equal(t, mioty.FormatEUI64(exportTestEpEUI), row["epEui"])
	assert.Equal(t, mioty.FormatEUI64(exportTestBsEUI), row["bsEui"])
	assert.Equal(t, "9007199254740993", row["opId"])
	assert.Equal(t, time.Unix(0, exportTestRxTime).UTC().Format(time.RFC3339Nano), row["rxTime"])
	assert.Equal(t, "002a", row["userData"])
	for _, key := range []string{"eqSnr", "profile", "mode", "dlOpen", "dlAck", "duplicate", "subpackets"} {
		assert.Contains(t, row, key)
	}
}

// Both formats carry the same fields under the same names.
func TestExport_CSVAndJSONShareTheFields(t *testing.T) {
	records, err := csv.NewReader(bytes.NewReader(exportOf(t, ExportFormatCSV))).ReadAll()
	require.NoError(t, err)
	require.Len(t, records, 2)

	var rows []map[string]any
	require.NoError(t, json.Unmarshal(exportOf(t, ExportFormatJSON), &rows))
	keys := make([]string, 0, len(rows[0]))
	for key := range rows[0] {
		keys = append(keys, key)
	}
	assert.ElementsMatch(t, keys, records[0])

	byHeader := make(map[string]string, len(records[0]))
	for i, header := range records[0] {
		byHeader[header] = records[1][i]
	}
	assert.Equal(t, mioty.FormatEUI64(exportTestEpEUI), byHeader["epEui"])
	assert.Equal(t, "11.50", byHeader["eqSnr"])
	assert.Equal(t, "true", byHeader["dlAck"])
}

// A reading no station of the viewer heard exports without station, station
// time or signal, empty in CSV and null in JSON; a real zero stays zero.
func TestExport_AHiddenReadingHasNoStationTimeOrSignalAndARealZeroStays(t *testing.T) {
	hidden := &mioty.ULDataMessage{ID: "h", EpEui: exportTestEpEUI, ReceptionHidden: true, UserData: []byte{1}}
	zero := &mioty.ULDataMessage{ID: "z", EpEui: exportTestEpEUI, BsEui: exportTestBsEUI, RxTime: exportTestRxTime, UserData: []byte{2}}
	msgs := []*mioty.ULDataMessage{hidden, zero}

	jsonOut, err := encodeExport(msgs, ExportFormatJSON)
	require.NoError(t, err)
	var rows []map[string]any
	require.NoError(t, json.Unmarshal(jsonOut, &rows))
	assert.Nil(t, rows[0]["snr"])
	assert.Nil(t, rows[0]["rssi"])
	assert.Equal(t, "", rows[0]["rxTime"])
	assert.Equal(t, "", rows[0]["bsEui"])
	assert.Equal(t, 0.0, rows[1]["snr"])
	assert.Equal(t, 0.0, rows[1]["rssi"])

	csvOut, err := encodeExport(msgs, ExportFormatCSV)
	require.NoError(t, err)
	records, err := csv.NewReader(bytes.NewReader(csvOut)).ReadAll()
	require.NoError(t, err)
	header := map[string]int{}
	for i, name := range records[0] {
		header[name] = i
	}
	for _, column := range []string{"snr", "rssi", "rxTime", "bsEui"} {
		idx, ok := header[column]
		require.True(t, ok, column)
		assert.Empty(t, records[1][idx], column)
	}
	assert.Equal(t, "0.00", records[2][header["snr"]])
}

// The export names when KiloCenter first received each reading, right after
// the station's reception time, also for a reading no station of the viewer heard.
func TestExport_EveryRowCarriesWhenKiloCenterFirstReceivedIt(t *testing.T) {
	first := time.Date(2026, 12, 1, 8, 0, 5, 123456789, time.UTC)
	seen := &mioty.ULDataMessage{ID: "a", EpEui: exportTestEpEUI, BsEui: exportTestBsEUI, RxTime: exportTestRxTime, ReceivedAt: first}
	hidden := &mioty.ULDataMessage{ID: "b", EpEui: exportTestEpEUI, ReceptionHidden: true, ReceivedAt: first.Add(time.Second)}

	csvOut, err := encodeExport([]*mioty.ULDataMessage{seen, hidden}, ExportFormatCSV)
	require.NoError(t, err)
	records, err := csv.NewReader(bytes.NewReader(csvOut)).ReadAll()
	require.NoError(t, err)
	column := slices.Index(records[0], "receivedAt")
	assert.Equal(t, slices.Index(records[0], "rxTime")+1, column)
	assert.Equal(t, first.Format(time.RFC3339Nano), records[1][column])
	assert.Equal(t, first.Add(time.Second).Format(time.RFC3339Nano), records[2][column])

	jsonOut, err := encodeExport([]*mioty.ULDataMessage{seen}, ExportFormatJSON)
	require.NoError(t, err)
	var rows []map[string]any
	require.NoError(t, json.Unmarshal(jsonOut, &rows))
	assert.Equal(t, first.Format(time.RFC3339Nano), rows[0]["receivedAt"])
}
