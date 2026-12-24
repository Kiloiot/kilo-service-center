package bssci_test

import (
	"encoding/binary"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	bssci "github.com/Kiloiot/kilo-service-center/KC-Core/pkg/bssci"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/bssci/testutil"
	endpointstate "github.com/Kiloiot/kilo-service-center/KC-Core/pkg/endpoint"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/logger"
	pkgtestutil "github.com/Kiloiot/kilo-service-center/KC-Core/pkg/testutil"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/mioty"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/postgres"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/testsupport/teststore"
)

const (
	decisionOwnerTenant = int64(9701)
	decisionOtherTenant = int64(9702)
	decisionEUI         = uint64(0x70B3D5677011151F)
	decisionStation     = uint64(0x70B3D59CD00009F1)
)

// decisionRoute is a station connected to a server over a live database, with
// one endpoint of the owner registered.
type decisionRoute struct {
	db       *postgres.DB
	repos    *postgres.Repositories
	server   *bssci.Server
	session  *bssci.Session
	conn     *testutil.TestConn
	endpoint *models.EndPoint
}

func newDecisionRoute(t *testing.T) decisionRoute {
	t.Helper()
	db, cleanup := teststore.Setup(t)
	t.Cleanup(cleanup)
	ctx := pkgtestutil.TestContext()
	for _, tenant := range []int64{decisionOwnerTenant, decisionOtherTenant} {
		_, err := db.Exec(ctx, `INSERT INTO tenants (id, name, description, status, created_at, updated_at)
			VALUES ($1, $2, 'propagate decision test', 'active', NOW(), NOW())`, tenant, fmt.Sprintf("decision-%d", tenant))
		require.NoError(t, err)
	}
	repos := postgres.NewRepositories(db)
	endpoint := &models.EndPoint{Name: "decision", TenantID: decisionOwnerTenant, OwnerTenantID: decisionOwnerTenant,
		NwkSnKey: make([]byte, 16), EPClass: mioty.EndpointClassBidirectional}
	binary.BigEndian.PutUint64(endpoint.EUI[:], decisionEUI)
	require.NoError(t, repos.Endpoints.Create(ctx, endpoint))
	_, err := db.Exec(ctx, `INSERT INTO endpoint_sessions (endpoint_id, tenant_id, session_id, attach_cnt, status)
		VALUES ($1, $2, gen_random_uuid(), 1, 'active')`, endpoint.ID, decisionOwnerTenant)
	require.NoError(t, err)

	sessionSvc, downlinkSvc, statusSvc, connectionSvc, broadcaster, queueSerializer, auditLogger, tenantResolver, _ := bssci.CreateTestServices(logger.NewNop(), nil)
	server := bssci.NewTestServer(logger.NewNop(), bssci.RepositoryTestStore(db), nil, decisionOtherTenant,
		sessionSvc, downlinkSvc, statusSvc, connectionSvc, broadcaster, queueSerializer, auditLogger, tenantResolver)
	session, conn := openStation(server, decisionStation, "decision-station", true)
	return decisionRoute{db: db, repos: repos, server: server, session: session, conn: conn, endpoint: endpoint}
}

// decide records an attachment decision of the endpoint and returns the
// endpoint as a reader saw it right after.
func (r decisionRoute) decide(t *testing.T, tenantID, endpointID int64, status string) *models.EndPoint {
	t.Helper()
	ctx := pkgtestutil.TestContext()
	_, err := r.repos.Endpoints.RestateEndpointStatus(ctx, tenantID, endpointID, status)
	require.NoError(t, err)
	read, err := r.repos.Endpoints.GetByID(ctx, endpointID, tenantID)
	require.NoError(t, err)
	return read
}

func (r decisionRoute) sent(command string) int {
	r.conn.Mu.Lock()
	defer r.conn.Mu.Unlock()
	var count int
	for _, frame := range r.conn.SentMessages {
		if frame["command"] == command {
			count++
		}
	}
	return count
}

// BSSCI §5.8: an attPrp carries the attachment decision it was read under and
// is sent only while that decision stands, so a reconcile that read the
// endpoint attached before it was detached sends nothing stale.
func TestAttachPropagateOfASupersededDecisionIsNotSent(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping integration test in short mode")
	}
	r := newDecisionRoute(t)
	ctx := pkgtestutil.TestContext()
	readAttached := r.decide(t, decisionOwnerTenant, r.endpoint.ID, endpointstate.EndpointStatusAttached)
	require.NotNil(t, readAttached.AttachmentChangedAt)

	r.decide(t, decisionOwnerTenant, r.endpoint.ID, endpointstate.EndpointStatusDetached)
	require.NoError(t, r.server.SendAttachPropagateBySessionID(ctx, r.session.ID, readAttached))
	assert.Zero(t, r.sent(mioty.CmdAttachPropagate), "the detachment superseded the attachment that was read")

	current := r.decide(t, decisionOwnerTenant, r.endpoint.ID, endpointstate.EndpointStatusAttached)
	require.NoError(t, r.server.SendAttachPropagateBySessionID(ctx, r.session.ID, current))
	assert.Equal(t, 1, r.sent(mioty.CmdAttachPropagate), "the standing attachment is sent")
}

// BSSCI §5.9: a detPrp is sent only while the EUI was not attached again after
// the detachment it carries: not after a detach and reattach, not when a
// resumed station's reconcile read a detachment that a reattach overtook, and
// not for a deleted endpoint whose EUI another tenant registered and attached.
func TestDetachPropagateOfAnOvertakenDetachmentIsNotSent(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping integration test in short mode")
	}
	r := newDecisionRoute(t)
	ctx := pkgtestutil.TestContext()
	r.decide(t, decisionOwnerTenant, r.endpoint.ID, endpointstate.EndpointStatusAttached)
	readDetached := r.decide(t, decisionOwnerTenant, r.endpoint.ID, endpointstate.EndpointStatusDetached)

	r.decide(t, decisionOwnerTenant, r.endpoint.ID, endpointstate.EndpointStatusAttached)
	require.ErrorIs(t, r.server.SendDetachPropagate(r.session.ID, bssci.PropagatedEndpointOf(readDetached)), bssci.ErrDetachSuperseded)
	assert.Zero(t, r.sent(mioty.CmdDetachPropagate), "the reattachment overtook the detachment that was read")

	_, err := r.repos.Endpoints.DeleteByTenant(ctx, decisionOwnerTenant, r.endpoint.EUI[:])
	require.NoError(t, err)
	again := &models.EndPoint{Name: "decision-again", TenantID: decisionOtherTenant, OwnerTenantID: decisionOtherTenant,
		EUI: r.endpoint.EUI, NwkSnKey: make([]byte, 16), EPClass: mioty.EndpointClassBidirectional}
	require.NoError(t, r.repos.Endpoints.Create(ctx, again))
	r.decide(t, decisionOtherTenant, again.ID, endpointstate.EndpointStatusAttached)

	deleted := bssci.PropagatedEndpoint{EUI: decisionEUI, TenantID: decisionOwnerTenant, ID: r.endpoint.ID}
	require.ErrorIs(t, r.server.SendDetachPropagate(r.session.ID, deleted), bssci.ErrDetachSuperseded)
	assert.Zero(t, r.sent(mioty.CmdDetachPropagate), "the EUI is attached again under another tenant")

	r.decide(t, decisionOtherTenant, again.ID, endpointstate.EndpointStatusDetached)
	require.NoError(t, r.server.SendDetachPropagate(r.session.ID, deleted))
	assert.Equal(t, 1, r.sent(mioty.CmdDetachPropagate), "once the EUI is attached nowhere the detach is sent")
}
