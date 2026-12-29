package bssciservices

import (
	"context"
	"encoding/binary"
	"testing"

	"github.com/google/uuid"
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
	scopeOwnerTenant   = int64(9811)
	scopeForeignTenant = int64(9812)
	scopeEUI           = uint64(0x70B3D56770300001)
)

// answeringStation takes every propagate and confirms it in the table, as the answers of a station do.
type answeringStation struct {
	repo      *postgres.EndPointRepository
	sessionID int64
	endpoint  *models.EndPoint
	attached  int
	detached  int
}

func (s *answeringStation) current(ctx context.Context) *models.EndPoint {
	read, err := s.repo.GetByID(ctx, s.endpoint.ID, s.endpoint.TenantID)
	if err != nil {
		panic(err)
	}
	return read
}

func (s *answeringStation) confirm(ctx context.Context, decision models.AttachmentDecision) error {
	endpoint := s.current(ctx)
	_, err := s.repo.ConfirmStationAttachment(ctx, models.StationConfirmation{
		BaseStationSessionID: s.sessionID, TenantID: endpoint.TenantID, EndpointID: endpoint.ID, Decision: decision,
		DecidedAt: endpoint.AttachmentChangedAt, SetupNumber: endpoint.SetupNumber, SessionNumber: endpoint.SessionNumber,
	})
	return err
}

func (s *answeringStation) SendAttachPropagateBySessionID(ctx context.Context, _ string, _ *models.EndPoint) error {
	s.attached++
	return s.confirm(ctx, models.DecisionAttached)
}

func (s *answeringStation) SendAttachPropagateToSessions(context.Context, []string, *models.EndPoint) []error {
	return nil
}

func (s *answeringStation) SendDetachPropagate(string, pkgbssci.PropagatedEndpoint) error {
	s.detached++
	return s.confirm(testutil.TestContext(), models.DecisionDetached)
}

func (s *answeringStation) OpenPropagations(context.Context, string) ([]pkgbssci.OpenPropagation, error) {
	return nil, nil
}

// With the scope owner_stations a station of another company is detached from a pre-attached endpoint of the new
// rules once: the detach is confirmed for the decision in force, the state of the resumed station becomes known and
// the next synchronization sends nothing. Widening the scope again gives the station the endpoint.
func TestOwnerStationsScopeDetachIsConfirmedAndTheStationStateBecomesKnown(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping integration test in short mode")
	}
	db, cleanup := teststore.Setup(t)
	defer cleanup()
	ctx := testutil.TestContext()
	for _, tenant := range []int64{scopeOwnerTenant, scopeForeignTenant} {
		_, err := db.Exec(ctx, `INSERT INTO tenants (id, name, description, status, created_at, updated_at)
			VALUES ($1, $2, 'station scope test', 'active', NOW(), NOW())`, tenant, uuid.NewString())
		require.NoError(t, err)
	}
	repos := postgres.NewRepositories(db)
	endpoint := &models.EndPoint{Name: "scope", TenantID: scopeOwnerTenant, OwnerTenantID: scopeOwnerTenant,
		NwkSnKey: make([]byte, 16), EPClass: mioty.EndpointClassBidirectional}
	binary.BigEndian.PutUint64(endpoint.EUI[:], scopeEUI)
	require.NoError(t, repos.Endpoints.Create(ctx, endpoint))
	_, err := db.Exec(ctx, `UPDATE endpoints SET pre_attach = true, rules_status = $2, ep_status = $3, attachment_changed_at = clock_timestamp() WHERE id = $1`,
		endpoint.ID, models.RulesActive, models.EndpointStatusAttached)
	require.NoError(t, err)

	var stationID int64
	require.NoError(t, db.QueryRow(ctx, `INSERT INTO basestations (bs_eui, name, tenant_id, is_online, connection_type, service_center_url, created_at, updated_at)
		VALUES ($1, 'scope-station', $2, false, 'bssci', 'tls://localhost:5000', NOW(), NOW()) RETURNING id`,
		[]byte{0x70, 0xB3, 0xD5, 0x9C, 0xD0, 0x00, 0x09, 0xF2}, scopeForeignTenant).Scan(&stationID))
	request := &models.BaseStationSessionCreateRequest{BaseStationID: stationID, TenantID: scopeForeignTenant, CanResume: true, Encoding: mioty.EncodingMessagePack}
	created, err := repos.BaseStationSessions.CreateSession(ctx, request)
	require.NoError(t, err)
	_, err = db.Exec(ctx, `UPDATE basestation_sessions SET synchronized_at = NULL WHERE id = $1`, created.ID)
	require.NoError(t, err)

	station := &answeringStation{repo: repos.Endpoints, sessionID: created.ID, endpoint: endpoint}
	reconcile := func(scope models.NetworkKeyScope) {
		svc := NewPropagationService(repos.Endpoints, repos.Endpoints, station, NewStationReach(scope), logger.NewNop())
		session := propagation.BaseStationSession{ID: "scope-station", DatabaseSessionID: created.ID, TenantID: scopeForeignTenant, Resumed: true}
		require.NoError(t, svc.ReconcileBaseStation(ctx, session, nil))
	}
	known := func() bool {
		known, err := repos.Endpoints.StationStateKnown(ctx, created.ID)
		require.NoError(t, err)
		return known
	}

	reconcile(models.NetworkKeyOwnerStations)
	assert.Equal(t, 1, station.detached, "the station of another company is sent one detach")
	assert.Zero(t, station.attached)
	assert.False(t, known(), "a run that sent something does not make the state known")

	reconcile(models.NetworkKeyOwnerStations)
	assert.Equal(t, 1, station.detached, "the confirmed detach is not sent again")
	assert.True(t, known(), "a run with nothing left to send makes the state known")

	reconcile(models.NetworkKeyOwnerStations)
	assert.Equal(t, 1, station.detached)
	assert.Zero(t, station.attached)

	reconcile(models.NetworkKeyAllStations)
	assert.Equal(t, 1, station.attached, "with the wider scope the endpoint is attached there again")
}
