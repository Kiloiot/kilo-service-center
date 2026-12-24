package bssciservices

import (
	"testing"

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

// tenantEndpoint is an endpoint that has joined over the air, so its session key serves it at every station.
func tenantEndpoint(id int64, tenantID int64, eui uint64, epStatus string) *models.EndPoint {
	return &models.EndPoint{ID: id, TenantID: tenantID, EUI: models.EUI(mioty.EUI64(eui).ToBytes()), EpStatus: epStatus, Bidi: true, SessionNumber: 1, HasSession: true}
}

// RADIO §3.7.1.2, BSSCI §5.8: a new session of a station is sent the attached
// endpoints of every tenant; detached and never attached ones stay off it.
func TestReconcileSendsANewStationTheAttachedEndpointsOfEveryTenant(t *testing.T) {
	env := newPropagationTestEnv(t,
		tenantEndpoint(1, stationTenant, 0x70B3D56770111601, pkgbssci.EndpointStatusAttached),
		tenantEndpoint(2, foreignTenant, 0x70B3D56770111602, pkgbssci.EndpointStatusAttached),
		tenantEndpoint(3, foreignTenant, 0x70B3D56770111603, endpoint.EndpointStatusDetached),
		tenantEndpoint(4, stationTenant, 0x70B3D56770111604, endpoint.EndpointStatusDetached),
	)

	require.NoError(t, env.service.ReconcileBaseStation(testutil.TestContext(),
		propagation.BaseStationSession{ID: "station-new", TenantID: stationTenant}, nil))

	assert.Equal(t, map[string][]int64{"station-new": {1, 2}}, attachedBySession(env.sender))
	assert.Empty(t, env.sender.detaches, "a new session holds nothing to detach")
}

// BSSCI §3, §5.8, §5.9: a resumed station is sent the attachments and
// detachments of every tenant it lacks, and nothing it confirmed.
func TestReconcileSendsAResumedStationTheChangesOfEveryTenantItLacks(t *testing.T) {
	ownAttached := tenantEndpoint(1, stationTenant, 0x70B3D56770111611, pkgbssci.EndpointStatusAttached)
	foreignMissed := tenantEndpoint(2, foreignTenant, 0x70B3D56770111612, pkgbssci.EndpointStatusAttached)
	foreignHeld := tenantEndpoint(3, foreignTenant, 0x70B3D56770111613, pkgbssci.EndpointStatusAttached)
	foreignDetachedWhileAway := tenantEndpoint(4, foreignTenant, 0x70B3D56770111614, endpoint.EndpointStatusDetached)
	foreignDetachedBefore := tenantEndpoint(5, foreignTenant, 0x70B3D56770111615, endpoint.EndpointStatusDetached)
	env := newPropagationTestEnv(t, ownAttached, foreignMissed, foreignHeld, foreignDetachedWhileAway, foreignDetachedBefore)
	const station = int64(41)
	env.repo.stationHolds(station, heldBy(foreignHeld), heldBy(foreignDetachedWhileAway), confirmedAs(foreignDetachedBefore, models.DecisionDetached))

	require.NoError(t, env.service.ReconcileBaseStation(testutil.TestContext(),
		propagation.BaseStationSession{ID: "station-resumed", DatabaseSessionID: station, TenantID: stationTenant, Resumed: true}, nil))

	assert.Equal(t, map[string][]int64{"station-resumed": {1, 2}}, attachedBySession(env.sender))
	require.Len(t, env.sender.detaches, 1)
	assert.Equal(t, uint64(0x70B3D56770111614), env.sender.detaches[0].endpointEUI)
}

// An endpoint that has not joined yet can only be sent with the key it joins with: its own tenant's stations are
// given it, another tenant's station is not and gives it back.
func TestAnUnjoinedEndpointStaysWithTheStationsOfItsOwner(t *testing.T) {
	unjoined := tenantEndpoint(1, foreignTenant, 0x70B3D56770111631, pkgbssci.EndpointStatusAttached)
	unjoined.HasSession = false // it joined once, and a new network key ended that session
	owners := propagation.BaseStationSession{ID: "station-of-the-owner", BaseStationEUI: 0x0011223344556677, DatabaseSessionID: 51, TenantID: foreignTenant}
	others := propagation.BaseStationSession{ID: "station-of-another-tenant", BaseStationEUI: 0x8899AABBCCDDEEFF, DatabaseSessionID: 52, TenantID: stationTenant, Resumed: true}

	t.Run("triggered", func(t *testing.T) {
		env := newPropagationTestEnv(t, unjoined)
		require.NoError(t, env.service.TriggerEndpointPropagate(pkgcontext.WithTenantID(testutil.TestContext(), foreignTenant),
			unjoined.ID, []propagation.BaseStationSession{owners, others}))
		assert.Equal(t, map[string][]int64{owners.ID: {unjoined.ID}}, attachedBySession(env.sender))
	})
	t.Run("reconciled", func(t *testing.T) {
		env := newPropagationTestEnv(t, unjoined)
		env.repo.stationHolds(others.DatabaseSessionID, heldBy(unjoined))
		for _, station := range []propagation.BaseStationSession{owners, others} {
			require.NoError(t, env.service.ReconcileBaseStation(testutil.TestContext(), station, nil))
		}
		assert.Equal(t, map[string][]int64{owners.ID: {unjoined.ID}}, attachedBySession(env.sender))
		require.Len(t, env.sender.detaches, 1, "the key another tenant's station still holds is taken back")
		assert.Equal(t, others.ID, env.sender.detaches[0].sessionID)
	})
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
