package downlinks

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/testutil"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/mioty"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

const otherTenantsStation = uint64(0x70b3d59cd0000bb2)

// assertEventsNameNoOtherStation fails when a recorded event names the other
// tenant's station anywhere.
func assertEventsNameNoOtherStation(t *testing.T, f serviceFakes) {
	t.Helper()
	require.NotEmpty(t, f.audit.events)
	for _, ev := range f.audit.events {
		text, err := json.Marshal(ev)
		require.NoError(t, err)
		assert.NotContains(t, strings.ToUpper(string(text)), mioty.FormatEUI64(otherTenantsStation), ev.EventType)
	}
}

func TestDownlinkEvents_NeverNameAnotherTenantsStation(t *testing.T) {
	f := newServiceFakes()
	f.queuer.result.BsEui = otherTenantsStation
	f.revoker.station = otherTenantsStation
	svc := f.service(t)
	ctx := testutil.TestContext()

	_, err := svc.Queue(ctx, serviceOwner, Content{Payloads: [][]byte{{0x01}}, Priority: 2})
	require.NoError(t, err)
	result, err := svc.Revoke(ctx, Target{Owner: serviceOwner, QueID: serviceQueID})
	require.NoError(t, err)

	assert.Equal(t, RevokeStatusInitiated, result.Status, "the revoke still went to the holding station")
	assertEventsNameNoOtherStation(t, f)
	assert.Equal(t, models.EventTypeDownlinkRevokeRequested, f.audit.events[1].EventType)
}
