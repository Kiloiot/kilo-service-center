package bssciservices

import (
	"context"
	"encoding/binary"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	pkgbssci "github.com/Kiloiot/kilo-service-center/KC-Core/pkg/bssci"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/logger"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/propagation"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/testutil"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/mioty"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/postgres"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/testsupport/teststore"
)

const (
	reconcileLoadTenant    = int64(9801)
	reconcileLoadEndpoints = 2000
	reconcileLoadStations  = 8
	reconcileLoadEUIBase   = uint64(0x70B3D56770200000)
)

// countingStation takes every propagate it is sent and counts them.
type countingStation struct{ attached atomic.Int64 }

func (s *countingStation) SendAttachPropagateBySessionID(context.Context, string, *models.EndPoint) error {
	s.attached.Add(1)
	return nil
}

func (s *countingStation) SendAttachPropagateToSessions(_ context.Context, sessionIDs []string, _ *models.EndPoint) []error {
	s.attached.Add(int64(len(sessionIDs)))
	return nil
}

func (s *countingStation) SendDetachPropagate(string, pkgbssci.PropagatedEndpoint) error { return nil }

func (s *countingStation) OpenPropagations(context.Context, string) ([]pkgbssci.OpenPropagation, error) {
	return nil, nil
}

// The reconcile of a station that connects with a new session reads every
// attachment from Postgres a page at a time; several stations reconnecting at
// once, as after a service center restart, read at most
// maxConcurrentReconciles at a time. The durations are logged for the
// propagation runbook ("Reconcile load").
func TestReconcileLoadOnPostgres(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping integration test in short mode")
	}
	db, cleanup := teststore.Setup(t)
	defer cleanup()
	ctx := testutil.TestContext()
	_, err := db.Exec(ctx, `INSERT INTO tenants (id, name, description, status, created_at, updated_at)
		VALUES ($1, 'Reconcile Load Tenant', 'reconcile load test', 'active', NOW(), NOW())`, reconcileLoadTenant)
	require.NoError(t, err)
	endpoints := postgres.NewRepositories(db).Endpoints
	for i := 0; i < reconcileLoadEndpoints; i++ {
		endpoint := &models.EndPoint{Name: "reconcile-load", TenantID: reconcileLoadTenant, OwnerTenantID: reconcileLoadTenant,
			NwkSnKey: make([]byte, 16), EPClass: mioty.EndpointClassBidirectional}
		binary.BigEndian.PutUint64(endpoint.EUI[:], reconcileLoadEUIBase+uint64(i))
		require.NoError(t, endpoints.Create(ctx, endpoint))
	}
	_, err = db.Exec(ctx, `UPDATE endpoints SET ep_status = $2, attachment_changed_at = clock_timestamp() WHERE tenant_id = $1`,
		reconcileLoadTenant, pkgbssci.EndpointStatusAttached)
	require.NoError(t, err)

	station := &countingStation{}
	svc := NewPropagationService(endpoints, endpoints, station, NewStationReach(models.NetworkKeyAllStations), logger.NewNop())
	fresh := func(id string) propagation.BaseStationSession {
		return propagation.BaseStationSession{ID: id, TenantID: reconcileLoadTenant}
	}

	started := time.Now()
	require.NoError(t, svc.ReconcileBaseStation(ctx, fresh("reconcile-load-single"), nil))
	single := time.Since(started)
	require.EqualValues(t, reconcileLoadEndpoints, station.attached.Load(), "a new session is sent every attachment")

	station.attached.Store(0)
	var wg sync.WaitGroup
	errs := make([]error, reconcileLoadStations)
	started = time.Now()
	for i := range reconcileLoadStations {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs[i] = svc.ReconcileBaseStation(ctx, fresh("reconcile-load-"+string(rune('a'+i))), nil)
		}()
	}
	wg.Wait()
	concurrent := time.Since(started)
	for _, err := range errs {
		assert.NoError(t, err)
	}
	assert.EqualValues(t, reconcileLoadEndpoints*reconcileLoadStations, station.attached.Load(), "every station is sent every attachment")

	t.Logf("reconcile of %d attachments: one station %s; %d stations at once, %d reading at a time: %s",
		reconcileLoadEndpoints, single, reconcileLoadStations, maxConcurrentReconciles, concurrent)
}
