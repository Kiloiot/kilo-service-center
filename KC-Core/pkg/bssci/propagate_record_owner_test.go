package bssci

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/mioty"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

// An attach propagate recovery record names its endpoint, owner and decision
// time whether it is still the live record the send path wrote (int64) or one
// reloaded from the database (JSON number), so its completion never falls back
// to the tenant of the base station that received the propagate.
func TestAttachPropagateRecordReadsLiveAndReloadedRecords(t *testing.T) {
	const (
		owner      = int64(100)
		endpointID = int64(31)
	)
	decidedAt := time.Date(2027, time.March, 1, 9, 0, 0, 0, time.UTC)
	want := PropagatedEndpoint{EUI: TestEpEui01, TenantID: owner, ID: endpointID, DecidedAt: &decidedAt}
	eui := mioty.FormatEUI64(TestEpEui01)
	records := map[string]map[string]interface{}{
		"live record": {models.EventDetailKeyEpEui: eui, metadataKeyTenantID: owner, metadataKeyEndpointID: endpointID,
			metadataKeyAttachmentDecidedAt: decidedAt.UnixNano()},
		"reloaded record (float)": {models.EventDetailKeyEpEui: eui, metadataKeyTenantID: float64(owner),
			metadataKeyEndpointID: float64(endpointID), metadataKeyAttachmentDecidedAt: json.Number("1803891600000000000")},
		"reloaded record (number)": {models.EventDetailKeyEpEui: eui, metadataKeyTenantID: json.Number("100"),
			metadataKeyEndpointID: json.Number("31"), metadataKeyAttachmentDecidedAt: json.Number("1803891600000000000")},
	}
	for name, metadata := range records {
		t.Run(name, func(t *testing.T) {
			record, ok := attachPropagateRecordOf(metadata)
			assert.True(t, ok)
			assert.Equal(t, want, record)
		})
	}

	_, ok := attachPropagateRecordOf(map[string]interface{}{models.EventDetailKeyEpEui: eui})
	assert.False(t, ok, "a record without an owner is reported as such")
}
