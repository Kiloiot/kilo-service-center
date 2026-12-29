package bssciservices

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	pkgbssci "github.com/Kiloiot/kilo-service-center/KC-Core/pkg/bssci"
	endpointstate "github.com/Kiloiot/kilo-service-center/KC-Core/pkg/endpoint"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/logger"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/propagation"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/testutil"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/postgres"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/testsupport/teststore"
)

// A base station of another tenant than the endpoint's owner is part of the
// same radio network: a new session is sent the attachment and a resumed one
// that recorded nothing the detachment.
func TestReconcileSendsTheStationOfAnotherTenantTheEndpointsOfTheOwner(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping integration test in short mode")
	}
	const stationTenant = concurrentAttachTenant + 1
	db, cleanup := teststore.Setup(t)
	defer cleanup()
	ctx := testutil.TestContext()
	endpointID := seedConcurrentAttachEndpoint(t, db, nil)
	_, err := db.Exec(ctx, `INSERT INTO endpoint_sessions (endpoint_id, tenant_id, session_id, attach_cnt, status)
		VALUES ($1, $2, gen_random_uuid(), 1, 'active')`, endpointID, concurrentAttachTenant)
	require.NoError(t, err)
	endpoints := postgres.NewRepositories(db).Endpoints
	changed, err := endpoints.TransitionEndpointStatus(ctx, concurrentAttachTenant, endpointID, pkgbssci.EndpointStatusAttached)
	require.NoError(t, err)
	require.True(t, changed)

	stations := &mockAttachPropagateSender{}
	svc := NewPropagationService(endpoints, endpoints, stations, NewStationReach(models.NetworkKeyAllStations), logger.NewNop())
	require.NoError(t, svc.ReconcileBaseStation(ctx, propagation.BaseStationSession{ID: "new-station", TenantID: stationTenant}, nil))
	require.Len(t, stations.calls, 1, "the new station is sent the owner's attachment")
	assert.Equal(t, endpointID, stations.calls[0].endpoint.ID)
	assert.Equal(t, concurrentAttachTenant, stations.calls[0].endpoint.TenantID, "the endpoint keeps its owner")

	detached, err := endpointstate.DetachEndpoint(ctx, endpoints, concurrentAttachTenant, endpointID, nil)
	require.NoError(t, err)
	require.True(t, detached)
	resumed := &mockAttachPropagateSender{}
	svc = NewPropagationService(endpoints, endpoints, resumed, NewStationReach(models.NetworkKeyAllStations), logger.NewNop())
	require.NoError(t, svc.ReconcileBaseStation(ctx,
		propagation.BaseStationSession{ID: "resumed-station", TenantID: stationTenant, Resumed: true}, nil))
	assert.Equal(t, []detachCall{{sessionID: "resumed-station", endpointEUI: concurrentAttachEUI, owner: concurrentAttachTenant}}, resumed.detaches,
		"the detPrp names the endpoint's owner, not the station's tenant")
}
