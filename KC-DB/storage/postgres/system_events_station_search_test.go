package postgres

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
	"github.com/Kiloiot/kilo-service-center/pkg/clock"
	"github.com/Kiloiot/kilo-service-center/pkg/logger"
)

const (
	searchForeignStation = "70B3D59CD00009E6"
	searchOwnStation     = "70B3D59CD0000001"
	searchEndpoint       = "70B3D5677011FF01"
	searchPayload        = "0123456789ABCDEF"
	searchTenant         = "321"
	searchAboutStation   = "basestation_online"
)

type searchedEvents struct {
	attached, failed, online, own, reported, rejected, sent string
}

// storeSearchedEvents writes events the way an older release did, naming stations of both companies.
func storeSearchedEvents(t *testing.T) (*SystemEventStore, searchedEvents) {
	t.Helper()
	_, db, _ := downlinkRepositoriesFixture(t)
	_, err := db.Exec(`INSERT INTO basestations (bs_eui, name, tenant_id) VALUES (decode($1, 'hex'), 'Roof', 321), (decode($2, 'hex'), 'Munich', 322)`,
		searchOwnStation, searchForeignStation)
	require.NoError(t, err)
	insert := func(eventType, sourceType, source, title, details string) string {
		var id string
		require.NoError(t, db.Get(&id, `INSERT INTO system_events (tenant_id, event_type, event_category, severity, source_type,
			source_name, title, description, data, status, occurred_at, recorded_at)
			VALUES (321, $1, 'endpoint', 'info', $2, $3, $4::text, $4::text, $5::jsonb, 'new', NOW(), NOW()) RETURNING id`,
			eventType, sourceType, source, title, details))
		return id
	}
	foreign := `{"epEui":"` + searchEndpoint + `","bsEui":"` + searchForeignStation + `","baseStationName":"Munich"}`
	return NewSystemEventStore(db.DB, clock.SystemClock{}, logger.Get()), searchedEvents{
		attached: insert("endpoint_attached", "endpoint", searchEndpoint, "Attached via Munich ("+searchForeignStation+")", foreign),
		failed:   insert("attach_operation_failed", "endpoint", searchEndpoint, "Failed on "+searchForeignStation, `{"epEui":"`+searchEndpoint+`","bsEui":"none"}`),
		online:   insert(searchAboutStation, "basestation", searchForeignStation, "Station online "+searchForeignStation, `{"bsEui":"`+searchForeignStation+`"}`),
		own:      insert("endpoint_attached", "endpoint", searchEndpoint, "Attached via Roof ("+searchOwnStation+"): SNR=3.5 dB, RSSI=-61.0 dBm", `{"epEui":"`+searchEndpoint+`","bsEui":"`+searchOwnStation+`"}`),
		reported: insert("dl_rx_status_received", "endpoint", searchEndpoint, "Reception through base station "+searchForeignStation+": SNR=7.5 dB, RSSI=-97.5 dBm", foreign),
		rejected: insert("attach_propagate_failed", "basestation", searchForeignStation, "Attach propagate failed for endpoint "+searchEndpoint+" on BS "+searchForeignStation, `{"epEui":"`+searchEndpoint+`"}`),
		sent:     insert("dl_data_sent", "endpoint", searchEndpoint, "Sent, payload "+searchPayload, `{"epEui":"`+searchEndpoint+`"}`),
	}
}

func searchEvents(t *testing.T, store *SystemEventStore, search string, wholeTypes []string) []string {
	t.Helper()
	filter := models.SystemEventFilter{TenantID: searchTenant, SearchText: search, SearchedWholeTypes: wholeTypes, Limit: scopeTestPage}
	events, err := store.GetEvents(t.Context(), filter)
	require.NoError(t, err)
	total, err := store.CountEvents(t.Context(), filter)
	require.NoError(t, err)
	assert.EqualValues(t, len(events), total, "the count agrees with the page")
	ids := make([]string, len(events))
	for i, event := range events {
		ids[i] = event.ID
	}
	return ids
}

// A search finds an event only by what its viewer sees of it, so neither the
// number, the name nor the signal of another company's station confirms that
// the station heard a device.
func TestGetEvents_ASearchLimitedToWhatTheViewerSeesConfirmsNoForeignStation(t *testing.T) {
	store, stored := storeSearchedEvents(t)
	about := []string{searchAboutStation}
	cases := map[string]struct {
		search string
		whole  []string
		found  []string
	}{
		"a foreign station's number": {searchForeignStation, about, []string{stored.online}},
		"a foreign station's name":   {"Munich", about, nil},
		"a foreign station's signal": {"-97.5", about, nil},
		"the own station's number":   {searchOwnStation, about, []string{stored.own}},
		"the own station's name":     {"Roof", about, []string{stored.own}},
		"the own station's signal":   {"-61.0", about, []string{stored.own}},
		"the endpoint":               {searchEndpoint, about, []string{stored.attached, stored.failed, stored.own, stored.reported, stored.rejected, stored.sent}},
		"a word of the event":        {"reception", about, []string{stored.reported}},
		"a payload that looks alike": {searchPayload, about, []string{stored.sent}},
		"an administrator, number":   {searchForeignStation, nil, []string{stored.attached, stored.failed, stored.online, stored.reported, stored.rejected}},
		"an administrator, name":     {"Munich", nil, []string{stored.attached}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			assert.ElementsMatch(t, tc.found, searchEvents(t, store, tc.search, tc.whole))
		})
	}
}
