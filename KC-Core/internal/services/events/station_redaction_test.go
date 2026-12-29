package events

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Kiloiot/kilo-service-center/KC-Core/internal/adapters/streamwake"
	"github.com/Kiloiot/kilo-service-center/KC-Core/internal/services/eventview"
	"github.com/Kiloiot/kilo-service-center/KC-Core/internal/services/grpcservices"
	"github.com/Kiloiot/kilo-service-center/KC-Core/internal/testsupport/stationtest"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/authz"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/bssci"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/stationview"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/testutil"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/mioty"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

const redactionEp = "70B3D59CD0009E01"

// storedByAnOlderRelease is an event as the previous release wrote it, naming
// the station that heard the endpoint by its real number.
func storedByAnOlderRelease(id, eventType, title, description string, details map[string]interface{}) *models.SystemEvent {
	raw, err := json.Marshal(details)
	if err != nil {
		panic(err)
	}
	return &models.SystemEvent{ID: id, EventType: eventType, Title: title, Description: description, Details: raw, CreatedAt: time.Now()}
}

func olderReleaseEvents(station uint64) []*models.SystemEvent {
	bs := mioty.FormatEUI64(station)
	return []*models.SystemEvent{
		storedByAnOlderRelease("attach", models.EventTypeEndpointAttached, "Endpoint attached via "+bs, "Endpoint "+redactionEp+" attached via base station "+bs,
			map[string]interface{}{"epEui": redactionEp, "bsEui": bs, "rxTime": 1700000000, "rssi": -91.5, "snr": 4.5, "eqSnr": 5.5, "attachCnt": 3}),
		storedByAnOlderRelease("propagate", bssci.EventTypeAttachPropagateCompleted, fmt.Sprintf("Attach Propagate: EP %s to BS %s", redactionEp, bs), "Attach propagate to base station "+bs+" completed (opId 4)",
			map[string]interface{}{"epEui": redactionEp, "bsEui": bs, "success": true, "operation": "attach"}),
		storedByAnOlderRelease("dlres", models.EventTypeDLDataSent, "Downlink sent", "Downlink 9 sent through base station "+bs,
			map[string]interface{}{"epEui": redactionEp, "bsEui": bs, "queId": 9, "status": "sent"}),
		storedByAnOlderRelease("dlrx", bssci.EventTypeDLRxStatusReceived, "Downlink reception reported", "Endpoint "+redactionEp+" reported the reception of a downlink through base station "+bs+": SNR=7.5 dB, RSSI=-80.0 dBm",
			map[string]interface{}{"epEui": redactionEp, "bsEui": bs, "baseStationName": "Roof", "rxTime": 1700000001, "dlRxSnr": 7.5, "dlRxRssi": -80.0}),
		storedByAnOlderRelease("vm", bssci.EventTypeVMActivateSuccess, "VM Activate Success - MAC Type 1", "Successfully activated VM MAC type 1 for endpoint "+redactionEp+" on base station Roof ("+bs+")",
			map[string]interface{}{"epEui": redactionEp, "bsEui": bs, "baseStationName": "Roof", "macType": 1}),
	}
}

func serviceWithStoredEvents(owned ...uint64) *Service {
	store := newMockEventStore()
	store.add(olderReleaseEvents(otherStation)...)
	return New(store, &mockResolver{}, registrationAt{registered: true}, stationtest.Directory(stationtest.Owners{stationScopeTenant: owned}),
		time.Second, testStreamOverlap, streamwake.NewSignal(), 100, &mockLogger{})
}

func serialized(t *testing.T, events []*grpcservices.Event) string {
	t.Helper()
	var out strings.Builder
	for _, e := range events {
		row, err := json.Marshal(struct {
			*grpcservices.Event
			Data string
		}{e, string(e.Data)})
		require.NoError(t, err)
		out.Write(row)
	}
	return out.String()
}

func TestEvents_RowsOfAnOlderReleaseNameNoStationOfAnotherCompany(t *testing.T) {
	svc := serviceWithStoredEvents(ownStation)
	listed, _, err := svc.List(testutil.TestContext(), stationScopeTenant, nil, 10, 0)
	require.NoError(t, err)
	require.Len(t, listed, 5)

	seen := serialized(t, listed)
	assert.NotContains(t, seen, mioty.FormatEUI64(otherStation))
	assert.NotContains(t, seen, "Roof")
	for _, signal := range []string{"-91.5", "4.5", "5.5", "1700000001", "-80", "7.5", "SNR=", "RSSI="} {
		assert.NotContains(t, seen, signal)
	}
	assert.Contains(t, seen, redactionEp, "the endpoint stays named")
	assert.Contains(t, seen, bssci.ForeignStationLabel)
	assert.Contains(t, seen, "attachCnt", "what is not the station's stays")
}

func TestEvents_TheTenantsOwnStationStaysNamedInOlderRows(t *testing.T) {
	store := newMockEventStore()
	store.add(olderReleaseEvents(ownStation)...)
	svc := New(store, &mockResolver{}, registrationAt{registered: true}, stationtest.Directory(stationtest.Owners{stationScopeTenant: {ownStation}}),
		time.Second, testStreamOverlap, streamwake.NewSignal(), 100, &mockLogger{})

	listed, _, err := svc.List(testutil.TestContext(), stationScopeTenant, nil, 10, 0)

	require.NoError(t, err)
	assert.Contains(t, serialized(t, listed), mioty.FormatEUI64(ownStation))
}

func TestEvents_ASystemAdministratorSeesOlderRowsWhole(t *testing.T) {
	svc := serviceWithStoredEvents(ownStation)
	admin := authz.WithRoles(testutil.TestContext(), authz.AllRoles)

	listed, _, err := svc.List(admin, stationScopeTenant, nil, 10, 0)

	require.NoError(t, err)
	assert.Contains(t, serialized(t, listed), mioty.FormatEUI64(otherStation))
}

func TestEvents_APageIsOneStationLookupAndTheStoredRowsStayUntouched(t *testing.T) {
	store := newMockEventStore()
	store.add(olderReleaseEvents(otherStation)...)
	lookups := &countingSight{inner: stationtest.Directory(stationtest.Owners{stationScopeTenant: {ownStation}})}
	svc := New(store, &mockResolver{}, registrationAt{registered: true}, lookups, time.Second, testStreamOverlap, streamwake.NewSignal(), 100, &mockLogger{})

	_, _, err := svc.List(testutil.TestContext(), stationScopeTenant, nil, 10, 0)

	require.NoError(t, err)
	assert.Equal(t, 1, lookups.calls)
	assert.Contains(t, string(store.events[0].Details), mioty.FormatEUI64(otherStation), "no stored row is changed")
}

func TestEvents_AFailedStationLookupFailsTheListing(t *testing.T) {
	store := newMockEventStore()
	store.add(olderReleaseEvents(otherStation)...)
	svc := New(store, &mockResolver{}, registrationAt{registered: true}, &countingSight{err: assert.AnError}, time.Second, testStreamOverlap, streamwake.NewSignal(), 100, &mockLogger{})

	_, _, err := svc.List(testutil.TestContext(), stationScopeTenant, nil, 10, 0)

	require.ErrorIs(t, err, eventview.ErrStationView)
}

// countingSight counts the station lookups and can fail them.
type countingSight struct {
	inner StationSight
	calls int
	err   error
}

func (c *countingSight) Sight(ctx context.Context, viewer stationview.Viewer, euis ...uint64) (stationview.Sight, error) {
	c.calls++
	if c.err != nil {
		return stationview.Sight{}, c.err
	}
	return c.inner.Sight(ctx, viewer, euis...)
}

func newRedactionService(rows []*models.SystemEvent, owned ...uint64) (*Service, *mockEventStore) {
	store := newMockEventStore()
	store.add(rows...)
	svc := New(store, &mockResolver{}, registrationAt{registered: true}, stationtest.Directory(stationtest.Owners{stationScopeTenant: owned}),
		time.Second, testStreamOverlap, streamwake.NewSignal(), 100, &mockLogger{})
	return svc, store
}

// Events about a station are filed under its owner and name it for good, also
// once the station is deregistered.
func TestEvents_EventsAboutAStationStayNamedAfterItIsDeregistered(t *testing.T) {
	bs := mioty.FormatEUI64(otherStation)
	var rows []*models.SystemEvent
	for _, eventType := range eventview.New(nil, &mockLogger{}).SearchedAsSeen(testutil.TestContext(), stationScopeTenant) {
		rows = append(rows, storedByAnOlderRelease(eventType, eventType, "Station "+bs, "Base station "+bs+": SNR=1.5 dB, RSSI=-70.0 dBm",
			map[string]interface{}{"bsEui": bs, "baseStationName": "Roof"}))
	}
	svc, _ := newRedactionService(rows)

	listed, _, err := svc.List(testutil.TestContext(), stationScopeTenant, nil, 100, 0)

	require.NoError(t, err)
	require.Len(t, listed, len(rows))
	seen := serialized(t, listed)
	assert.NotContains(t, seen, bssci.ForeignStationLabel)
	assert.GreaterOrEqual(t, strings.Count(seen, bs), len(rows), "every event names its station")
}

// The texts a v2.1.0 installation wrote: the first of all connected stations in
// bsEui, further stations only in the text, an endpoint's number and a payload that look alike.
func TestEvents_StationsOnlyInTheTextOfAnOlderReleaseAreHidden(t *testing.T) {
	foreignA, foreignB := mioty.FormatEUI64(otherStation), "70B3D59CD0000777"
	own := mioty.FormatEUI64(ownStation)
	payload := "0123456789ABCDEF"
	rows := []*models.SystemEvent{
		storedByAnOlderRelease("two", bssci.EventTypeAttachOperationFailed, "Attach propagate failed for endpoint "+redactionEp, "Failed to propagate to base station "+foreignA+": "+foreignB+" refused; "+own+" timed out",
			map[string]interface{}{"epEui": redactionEp, "bsEui": foreignA}),
		storedByAnOlderRelease("title", bssci.EventTypeAttachPropagateFailed, "Attach propagate failed for endpoint "+redactionEp+" on BS "+foreignB, "Operation Failed",
			map[string]interface{}{"epEui": redactionEp, "bsEui": "none"}),
		storedByAnOlderRelease("payload", models.EventTypeDLDataSent, "Downlink sent", "Downlink 9 for endpoint "+redactionEp+" sent by base station "+foreignA+" after uplink packet counter 3, payload "+payload,
			map[string]interface{}{"epEui": redactionEp, "bsEui": foreignA}),
	}
	svc, _ := newRedactionService(rows, ownStation)

	listed, _, err := svc.List(testutil.TestContext(), stationScopeTenant, nil, 10, 0)

	require.NoError(t, err)
	seen := serialized(t, listed)
	assert.NotContains(t, seen, foreignA)
	assert.NotContains(t, seen, foreignB)
	assert.Contains(t, seen, own, "the viewer's own station stays named")
	assert.Contains(t, seen, redactionEp, "the endpoint stays named")
	assert.Contains(t, seen, payload, "a payload is not a station")
	assert.Contains(t, seen, bssci.ForeignStationLabel)
}

// A bsEui that cannot be read is treated as a station the viewer may not know.
func TestEvents_AnUnreadableStationDetailFailsClosed(t *testing.T) {
	foreign := mioty.FormatEUI64(otherStation)
	rows := []*models.SystemEvent{
		storedByAnOlderRelease("number", models.EventTypeDLDataSent, "Downlink sent", "Downlink sent by "+foreign,
			map[string]interface{}{"epEui": redactionEp, "bsEui": 8123456789, "rssi": -80.5}),
		storedByAnOlderRelease("broken", models.EventTypeDLDataSent, "Downlink sent", "Downlink sent by "+foreign,
			map[string]interface{}{"epEui": redactionEp, "bsEui": "not-a-number", "rssi": -81.5}),
	}
	svc, _ := newRedactionService(rows, ownStation)

	listed, _, err := svc.List(testutil.TestContext(), stationScopeTenant, nil, 10, 0)

	require.NoError(t, err)
	seen := serialized(t, listed)
	for _, leaked := range []string{foreign, "8123456789", "not-a-number", "-80.5", "-81.5"} {
		assert.NotContains(t, seen, leaked)
	}
}

// A company's search reads each event the way the list shows it; an administrator's reads it whole.
func TestEvents_ASearchIsLimitedToWhatTheViewerSees(t *testing.T) {
	svc, store := newRedactionService(nil, ownStation)
	filters := &grpcservices.EventFilters{Search: "Munich"}

	_, _, err := svc.List(testutil.TestContext(), stationScopeTenant, filters, 10, 0)
	require.NoError(t, err)
	assert.Contains(t, store.lastFilter.SearchedWholeTypes, models.EventTypeBSDeregistered)
	assert.NotContains(t, store.lastFilter.SearchedWholeTypes, models.EventTypeEndpointAttached)

	admin := authz.WithRoles(testutil.TestContext(), authz.AllRoles)
	_, _, err = svc.List(admin, stationScopeTenant, filters, 10, 0)
	require.NoError(t, err)
	assert.Nil(t, store.lastFilter.SearchedWholeTypes)
}

// An older release filed a rejected handover under the device's owner with the station as its source.
func TestEvents_TheSourceOfAnOlderRowNamesNoStationOfAnotherCompany(t *testing.T) {
	filed := func(station uint64) *models.SystemEvent {
		row := storedByAnOlderRelease("rejected", bssci.EventTypeAttachPropagateFailed, "Rejected attach for endpoint "+redactionEp, "Rejected", map[string]interface{}{"epEui": redactionEp})
		row.SourceType, row.SourceName = mioty.SourceTypeBaseStation, mioty.FormatEUI64(station)
		return row
	}
	svc, _ := newRedactionService([]*models.SystemEvent{filed(otherStation), filed(ownStation)}, ownStation)

	listed, _, err := svc.List(testutil.TestContext(), stationScopeTenant, nil, 10, 0)

	require.NoError(t, err)
	require.Len(t, listed, 2)
	assert.ElementsMatch(t, []string{"", mioty.FormatEUI64(ownStation)}, []string{listed[0].SourceName, listed[1].SourceName})
}
