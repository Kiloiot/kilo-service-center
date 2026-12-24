package adapters

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	eventsservice "github.com/Kiloiot/kilo-service-center/KC-Core/internal/services/events"
	"github.com/Kiloiot/kilo-service-center/KC-Core/internal/services/eventview"
	"github.com/Kiloiot/kilo-service-center/KC-Core/internal/testsupport/stationtest"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/logger"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/testutil"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/mioty"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

const (
	viewedOwnStation     uint64 = 0x70B3D59CD0000001
	viewedForeignStation uint64 = 0x70B3D59CD00009E6
	viewedEndpoint              = "70B3D59CD0009E01"
)

func ownStationsView() *eventview.View {
	return eventview.New(stationtest.Directory(stationtest.Owners{alertAdapterTenant: {viewedOwnStation}}), logger.NewNop())
}

// rejectedAtForeignStation are the two events an older release filed under the device's owner.
func rejectedAtForeignStation() []*models.SystemEvent {
	station := mioty.FormatEUI64(viewedForeignStation)
	details := json.RawMessage(`{"epEui":"` + viewedEndpoint + `","bsEui":"` + station + `"}`)
	return []*models.SystemEvent{
		{ID: "endpoint", SourceType: mioty.SourceTypeEndpoint, SourceName: viewedEndpoint, Title: "Attach propagate failed for endpoint " + viewedEndpoint + " on BS " + station, Details: details},
		{ID: "station", SourceType: mioty.SourceTypeBaseStation, SourceName: station, Title: "Rejected attach for endpoint " + viewedEndpoint, Details: details},
	}
}

func TestAlertStoreAdapter_AlertsNameNoStationOfAnotherCompany(t *testing.T) {
	store := &fakeAlertEventStore{events: rejectedAtForeignStation()}
	adapter := NewAlertStoreAdapter(store, ownStationsView(), alertAdapterRecent)

	listed, _, err := adapter.List(testutil.TestContext(), alertAdapterTenant, nil, 10, 0)
	require.NoError(t, err)
	summary, err := adapter.GetSummary(testutil.TestContext(), alertAdapterTenant)
	require.NoError(t, err)

	for _, alerts := range [][]byte{marshaled(t, listed), marshaled(t, summary.Recent)} {
		assert.NotContains(t, string(alerts), mioty.FormatEUI64(viewedForeignStation))
		assert.Contains(t, string(alerts), viewedEndpoint, "the endpoint stays named")
	}
}

type fakeOperationHistory struct{ events []models.SystemEvent }

func (f fakeOperationHistory) GetEndpointOperationsByID(context.Context, int64, int64, []string, time.Duration, int, int) ([]models.SystemEvent, error) {
	return f.events, nil
}

func TestOperationStatusAdapter_TheHistoryNamesNoStationOfAnotherCompany(t *testing.T) {
	var stored []models.SystemEvent
	for _, event := range rejectedAtForeignStation() {
		stored = append(stored, *event)
	}
	adapter := NewOperationStatusAdapter(fakeOperationHistory{events: stored}, ownStationsView())

	operations, err := adapter.GetEndpointOperations(testutil.TestContext(), 1, alertAdapterTenant, 10, 0)

	require.NoError(t, err)
	require.Len(t, operations, len(stored))
	assert.NotContains(t, string(marshaled(t, operations)), mioty.FormatEUI64(viewedForeignStation))
	assert.Contains(t, operations[0].Title, viewedEndpoint)
}

const countSeenByTheViewer = int64(1)

// A total an administrator counted must not answer a company's search for the same words.
func TestCachedSystemEventStore_ASearchLimitedToItsViewerHasItsOwnTotal(t *testing.T) {
	inner := &fakeStore{countVal: testCachedCount}
	cache := newTestCountCache(t, inner, &steppingClock{now: testClockStart})
	whole := &eventsservice.EventFilter{Search: "Munich"}
	limited := &eventsservice.EventFilter{Search: "Munich", SearchedWholeTypes: []string{models.EventTypeBaseStationOnline}}

	_, err := cache.CountEvents(testutil.TestContext(), alertAdapterTenant, whole)
	require.NoError(t, err)
	inner.countVal = countSeenByTheViewer
	total, err := cache.CountEvents(testutil.TestContext(), alertAdapterTenant, limited)

	require.NoError(t, err)
	assert.Equal(t, countSeenByTheViewer, total)
}

func marshaled(t *testing.T, value interface{}) []byte {
	t.Helper()
	out, err := json.Marshal(value)
	require.NoError(t, err)
	return out
}
