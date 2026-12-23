package bssciservices

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	pkgbssci "github.com/Kiloiot/kilo-service-center/KC-Core/pkg/bssci"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/endpoint"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/propagation"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/testutil"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/mioty"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
	pkgcontext "github.com/Kiloiot/kilo-service-center/pkg/context"
)

// The base stations of one service center form one radio network: a station
// holds the keys of every tenant's attached endpoints, while each endpoint's
// data stays with its owner.
const (
	stationTenant = int64(4)
	foreignTenant = int64(1)
)

func tenantEndpoint(id int64, tenantID int64, eui uint64, epStatus string) *models.EndPoint {
	return &models.EndPoint{ID: id, TenantID: tenantID, EUI: models.EUI(mioty.EUI64(eui).ToBytes()), EpStatus: epStatus, Bidi: true}
}

// RADIO §3.7.1.2, BSSCI §5.8: a new session of a station approved for the
// shared network is sent the attached endpoints of every tenant, any other
// station only its own tenant's; detached and never attached ones stay off it.
func TestReconcileSendsANewStationTheAttachedEndpointsInItsReach(t *testing.T) {
	for _, tc := range []struct {
		approved bool
		attached []int64
	}{{approved: true, attached: []int64{1, 2}}, {approved: false, attached: []int64{1}}} {
		env := newPropagationTestEnv(t,
			tenantEndpoint(1, stationTenant, 0x70B3D56770111601, pkgbssci.EndpointStatusAttached),
			tenantEndpoint(2, foreignTenant, 0x70B3D56770111602, pkgbssci.EndpointStatusAttached),
			tenantEndpoint(3, foreignTenant, 0x70B3D56770111603, endpoint.EndpointStatusDetached),
			tenantEndpoint(4, stationTenant, 0x70B3D56770111604, endpoint.EndpointStatusDetached),
		)
		env.repo.attachmentChanged(3, time.Unix(1_800_000_000, 0))

		require.NoError(t, env.service.ReconcileBaseStation(testutil.TestContext(), propagation.BaseStationSession{
			ID: "station-new", TenantID: stationTenant, Reach: propagation.NewReach(tc.approved, stationTenant),
		}, nil))

		assert.Equal(t, map[string][]int64{"station-new": tc.attached}, attachedBySession(env.sender), "approved: %v", tc.approved)
		assert.Empty(t, env.sender.detaches, "a new session holds nothing to detach")
	}
}

// BSSCI §3, §5.8, §5.9: a resumed station is sent the attachments and
// detachments in its reach decided while it was away, and nothing decided
// before it left.
func TestReconcileSendsAResumedStationTheChangesInItsReachSinceItLeft(t *testing.T) {
	stationLeft := time.Unix(1_800_000_000, 0)
	for _, tc := range []struct {
		approved bool
		attached []int64
		detached []uint64
	}{
		{approved: true, attached: []int64{1, 2}, detached: []uint64{0x70B3D56770111614}},
		{approved: false, attached: []int64{1}, detached: []uint64{0x70B3D56770111616}},
	} {
		env := newPropagationTestEnv(t,
			tenantEndpoint(1, stationTenant, 0x70B3D56770111611, pkgbssci.EndpointStatusAttached),
			tenantEndpoint(2, foreignTenant, 0x70B3D56770111612, pkgbssci.EndpointStatusAttached),
			tenantEndpoint(3, foreignTenant, 0x70B3D56770111613, pkgbssci.EndpointStatusAttached),
			tenantEndpoint(4, foreignTenant, 0x70B3D56770111614, endpoint.EndpointStatusDetached),
			tenantEndpoint(5, foreignTenant, 0x70B3D56770111615, endpoint.EndpointStatusDetached),
			tenantEndpoint(6, stationTenant, 0x70B3D56770111616, endpoint.EndpointStatusDetached),
		)
		env.repo.attachmentChanged(1, stationLeft.Add(time.Minute))
		env.repo.attachmentChanged(2, stationLeft.Add(time.Minute))
		env.repo.attachmentChanged(3, stationLeft.Add(-time.Minute))
		env.repo.attachmentChanged(4, stationLeft.Add(time.Minute))
		env.repo.attachmentChanged(5, stationLeft.Add(-time.Minute))
		if !tc.approved {
			env.repo.attachmentChanged(6, stationLeft.Add(time.Minute))
		}

		require.NoError(t, env.service.ReconcileBaseStation(testutil.TestContext(), propagation.BaseStationSession{
			ID: "station-resumed", TenantID: stationTenant, Reach: propagation.NewReach(tc.approved, stationTenant),
			Resumed: true, DisconnectedAt: &stationLeft,
		}, nil))

		assert.Equal(t, map[string][]int64{"station-resumed": tc.attached}, attachedBySession(env.sender), "approved: %v", tc.approved)
		var detached []uint64
		for _, d := range env.sender.detaches {
			detached = append(detached, d.endpointEUI)
		}
		assert.Equal(t, tc.detached, detached, "approved: %v", tc.approved)
	}
}

// BSSCI §5.8, RADIO §3.7.1.2: an endpoint attached at one station is sent to
// every connected station, whichever tenant registered it.
func TestTriggerEndpointPropagateSendsEveryConnectedStation(t *testing.T) {
	ep := tenantEndpoint(1001, foreignTenant, 0x70B3D56770111621, pkgbssci.EndpointStatusAttached)
	env := newPropagationTestEnv(t, ep)
	sessions := []propagation.BaseStationSession{
		{ID: "station-of-the-owner", BaseStationEUI: 0x0011223344556677, TenantID: foreignTenant},
		{ID: "station-of-another-tenant", BaseStationEUI: 0x8899AABBCCDDEEFF, TenantID: stationTenant},
	}

	require.NoError(t, env.service.TriggerEndpointPropagate(
		pkgcontext.WithTenantID(testutil.TestContext(), foreignTenant), ep.ID, sessions))

	assert.Equal(t, map[string][]int64{
		"station-of-the-owner":      {ep.ID},
		"station-of-another-tenant": {ep.ID},
	}, attachedBySession(env.sender))
}
