package bssci

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Kiloiot/kilo-service-center/KC-Core/internal/testsupport/stationtest"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/testutil"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/mioty"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

const (
	eventSignalRxTime = int64(1790600960702975291)
	eventSignalRssi   = -77.5
	eventSignalSnr    = 8.25
)

func eventSignalKeys() []string {
	return []string{models.EventDetailKeyRxTime, models.EventDetailKeyRssi, models.EventDetailKeySnr,
		models.EventDetailKeyDlRxRssi, models.EventDetailKeyDlRxSnr, models.EventDetailKeyBsEui}
}

func detailsOf(t *testing.T, event *models.SystemEvent) map[string]interface{} {
	t.Helper()
	details := map[string]interface{}{}
	require.NoError(t, json.Unmarshal(event.Details, &details))
	return details
}

func eventOfType(t *testing.T, f *attachFixture, eventType string) *models.SystemEvent {
	t.Helper()
	for _, event := range f.events.recorded() {
		if event.EventType == eventType {
			return event
		}
	}
	require.Failf(t, "event missing", "no %s event recorded", eventType)
	return nil
}

func recordAttachHeardBy(t *testing.T, owners stationtest.Owners) *models.SystemEvent {
	t.Helper()
	f := newAttachRoamingFixture(t, nil)
	f.server.stationSight = stationtest.Directory(owners)
	f.server.recordAttachEvent(testutil.TestContext(), f.session, attachRoamingOwnerTenant, TestEpEui01, map[string]interface{}{
		"attachCnt": int64(attachRoamingAttachCnt), "rxTime": eventSignalRxTime, "rssi": eventSignalRssi, "snr": eventSignalSnr,
	})
	return eventOfType(t, f, models.EventTypeEndpointAttached)
}

func TestAttachEvent_OfAnotherCompanysStationCarriesNoStationSignalOrTime(t *testing.T) {
	details := detailsOf(t, recordAttachHeardBy(t, stationtest.Owners{attachRoamingServingTenant: {TestBsEui01}}))

	for _, key := range eventSignalKeys() {
		assert.NotContains(t, details, key)
	}
	assert.Equal(t, mioty.FormatEUI64(TestEpEui01), details[models.EventDetailKeyEpEui])
}

func TestAttachEvent_OfTheCompanysOwnStationCarriesItsSignalAndTime(t *testing.T) {
	details := detailsOf(t, recordAttachHeardBy(t, stationtest.Owners{attachRoamingOwnerTenant: {TestBsEui01}}))

	assert.EqualValues(t, eventSignalRssi, details[models.EventDetailKeyRssi])
	assert.EqualValues(t, eventSignalSnr, details[models.EventDetailKeySnr])
	assert.Equal(t, float64(eventSignalRxTime), details[models.EventDetailKeyRxTime])
	assert.Equal(t, mioty.FormatEUI64(TestBsEui01), details[models.EventDetailKeyBsEui])
}

func recordDLRxHeardBy(t *testing.T, owners stationtest.Owners) *models.SystemEvent {
	t.Helper()
	f := newAttachRoamingFixture(t, nil)
	f.server.stationSight = stationtest.Directory(owners)
	status := &mioty.DLRxStatus{EpEui: TestEpEui01, RxTime: eventSignalRxTime, PacketCnt: 3, DlRxSnr: eventSignalSnr, DlRxRssi: eventSignalRssi}
	f.server.recordDLRxStatus(testutil.TestContext(), f.session, attachRoamingOwnerTenant, status, 7)
	return eventOfType(t, f, EventTypeDLRxStatusReceived)
}

func TestDLRxStatusEvent_OfAnotherCompanysStationCarriesNoStationSignalOrTime(t *testing.T) {
	event := recordDLRxHeardBy(t, stationtest.Owners{})
	details := detailsOf(t, event)

	for _, key := range eventSignalKeys() {
		assert.NotContains(t, details, key)
	}
	assert.NotContains(t, event.Description, "dB")
	assert.NotContains(t, event.Description, "-77")
}

func TestDLRxStatusEvent_OfTheCompanysOwnStationCarriesItsSignal(t *testing.T) {
	details := detailsOf(t, recordDLRxHeardBy(t, stationtest.Owners{attachRoamingOwnerTenant: {TestBsEui01}}))

	assert.EqualValues(t, eventSignalRssi, details[models.EventDetailKeyDlRxRssi])
	assert.EqualValues(t, eventSignalSnr, details[models.EventDetailKeyDlRxSnr])
}
