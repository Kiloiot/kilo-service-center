package bssciservices

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Kiloiot/kilo-service-center/KC-Core/internal/testsupport/stationtest"
	pkgbssci "github.com/Kiloiot/kilo-service-center/KC-Core/pkg/bssci"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/logger"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/stationview"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/testutil"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/mioty"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

// otherTenantsStation is a station none of these tests' tenants registered.
const otherTenantsStation uint64 = 0x70B3D59CD0000BB3

// sharedNetworkStations registers to each test tenant only its own station.
func sharedNetworkStations() StationSight {
	return stationtest.Directory(stationtest.Owners{
		reporterQueuer.TenantID: {reporterStationEUI},
		decisionTestTenant:      {deciderTestStation},
	})
}

// unreachableOwners cannot tell which stations a tenant registered.
type unreachableOwners struct{}

func (unreachableOwners) OwnedStations(context.Context, int64, []uint64) ([]models.OwnedStation, error) {
	return nil, errors.New("station registry unreachable")
}

func reporterOver(t *testing.T, stations StationSight) *reporterFixture {
	t.Helper()
	f := &reporterFixture{acs: &recordingApplicationCenters{}, mqtt: &recordingResultPublisher{}, events: &mockEventStore{}, work: NewBackgroundWork()}
	audit := mustAuditLogger(t, f.events, queuedDownlinks{}, ownersStation)
	reporter, err := NewDownlinkResultReporter(f.acs, f.mqtt, audit, audit, stations, f.work, logger.NewNop())
	require.NoError(t, err)
	f.reporter = reporter
	return f
}

func sentBy(t *testing.T, f *reporterFixture, station uint64) (scaciResult, mqttResult mioty.DLDataResult) {
	t.Helper()
	txTime, packetCnt := int64(1700000000000000000), uint32(12)
	acQueID := reporterACQueueID
	result := mioty.DLDataResult{EpEui: reporterEndpointEUI, QueId: uint64(reporterQueueID), Result: mioty.ResultSent, TxTime: &txTime, PacketCnt: &packetCnt}
	session := &pkgbssci.Session{ProtocolSessionState: pkgbssci.ProtocolSessionState{BaseStationEUI: station}}
	f.reporter.ReportStationResult(testutil.TestContext(), reportedRow(reporterOrg, &acQueID), result, session)
	f.stop(t)
	require.Len(t, f.acs.delivered, 1)
	require.Len(t, f.mqtt.published, 1)
	return f.acs.delivered[0].result, f.mqtt.published[0].result
}

func TestDownlinkResult_NeverNamesAnotherTenantsStation(t *testing.T) {
	toApplicationCenter, toMQTT := sentBy(t, reporterOver(t, sharedNetworkStations()), otherTenantsStation)

	require.NotNil(t, toApplicationCenter.BsEui, "a sent result names a station to the Application Center")
	assert.Equal(t, stationview.StandInStation, *toApplicationCenter.BsEui)
	assert.Nil(t, toMQTT.BsEui)
	assert.Equal(t, mioty.ResultSent, toMQTT.Result)
}

func TestDownlinkResult_NamesTheTenantsOwnStation(t *testing.T) {
	toApplicationCenter, toMQTT := sentBy(t, reporterOver(t, sharedNetworkStations()), reporterStationEUI)

	require.NotNil(t, toApplicationCenter.BsEui)
	assert.Equal(t, reporterStationEUI, *toApplicationCenter.BsEui)
	require.NotNil(t, toMQTT.BsEui)
	assert.Equal(t, reporterStationEUI, *toMQTT.BsEui)
}

func TestDownlinkResult_NamesNoStationWhenTheStationsCannotBeFound(t *testing.T) {
	toApplicationCenter, toMQTT := sentBy(t, reporterOver(t, stationtest.Directory(unreachableOwners{})), reporterStationEUI)

	require.NotNil(t, toApplicationCenter.BsEui)
	assert.Equal(t, stationview.StandInStation, *toApplicationCenter.BsEui)
	assert.Nil(t, toMQTT.BsEui)
}

func TestMQTTAttachmentEvent_NeverNamesAnotherTenantsStation(t *testing.T) {
	org := uuid.New()
	events := &recordingAttachmentEvents{}
	notifier, err := NewMQTTAttachmentNotifier(events, tenantOrganizations{decisionTestTenant: org}, sharedNetworkStations(), logger.NewNop())
	require.NoError(t, err)
	attached := &pkgbssci.EPStatusData{EpEui: deciderTestEpEUI, EpStatus: pkgbssci.EndpointStatusAttached}
	foreign, own := otherTenantsStation, deciderTestStation

	notifier.NotifyEndpointStatus(testutil.TestContext(), EndpointStatusNotice{TenantID: decisionTestTenant, Status: attached, HeardBy: &foreign})
	notifier.NotifyEndpointStatus(testutil.TestContext(), EndpointStatusNotice{TenantID: decisionTestTenant, Status: attached, HeardBy: &own})

	require.Len(t, events.calls, 2, "the attach is still published")
	assert.Nil(t, events.calls[0].heardBy)
	require.NotNil(t, events.calls[1].heardBy)
	assert.Equal(t, own, *events.calls[1].heardBy)
}

func TestMQTTAttachmentEvent_NamesNoStationWhenTheStationsCannotBeFound(t *testing.T) {
	events := &recordingAttachmentEvents{}
	notifier, err := NewMQTTAttachmentNotifier(events, tenantOrganizations{decisionTestTenant: uuid.New()}, stationtest.Directory(unreachableOwners{}), logger.NewNop())
	require.NoError(t, err)
	own := deciderTestStation

	notifier.NotifyEndpointStatus(testutil.TestContext(), EndpointStatusNotice{TenantID: decisionTestTenant,
		Status: &pkgbssci.EPStatusData{EpEui: deciderTestEpEUI, EpStatus: pkgbssci.EndpointStatusAttached}, HeardBy: &own})

	require.Len(t, events.calls, 1)
	assert.Nil(t, events.calls[0].heardBy)
}

func TestMQTTUplinkEvent_AReadingNoOwnStationHeardCarriesNoStationSignalOrStationTime(t *testing.T) {
	msg := &mioty.ULDataMessage{EpEui: deciderTestEpEUI, BsEui: stationview.NoStation, ReceptionHidden: true, UserData: []byte{1},
		BaseStations: []mioty.BaseStationReception{}}

	body, err := json.Marshal(newMQTTUplinkEvent(msg))
	require.NoError(t, err)

	var event map[string]any
	require.NoError(t, json.Unmarshal(body, &event))
	for _, key := range []string{"bsEui", "rssi", "snr", "eqSnr", "rxTime", "rxDuration", "baseStations", "subpackets"} {
		assert.NotContains(t, event, key)
	}
	assert.Contains(t, event, "data")
}

func TestMQTTUplinkEvent_ARealZeroSignalIsKept(t *testing.T) {
	msg := &mioty.ULDataMessage{EpEui: deciderTestEpEUI, BsEui: deciderTestStation, SNR: 0, RSSI: 0, RxTime: 0,
		BaseStations: []mioty.BaseStationReception{{BsEui: deciderTestStation}}}

	body, err := json.Marshal(newMQTTUplinkEvent(msg))
	require.NoError(t, err)

	var event map[string]any
	require.NoError(t, json.Unmarshal(body, &event))
	assert.Equal(t, 0.0, event["snr"])
	assert.Equal(t, 0.0, event["rssi"])
	assert.Equal(t, 0.0, event["rxTime"])
	assert.Equal(t, strings.ToLower(mioty.FormatEUI64(deciderTestStation)), event["bsEui"])
}
