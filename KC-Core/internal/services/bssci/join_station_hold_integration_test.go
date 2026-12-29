package bssciservices

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/bssci"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/logger"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/testutil"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/adapters"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/mioty"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/postgres"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/testsupport/teststore"
	"github.com/Kiloiot/kilo-service-center/pkg/clock"
)

const (
	joinHoldOperationID = int64(41)
	joinHoldStationEUI  = uint64(0x70B3D59CD0001001)
	joinHoldOtherEUI    = uint64(0x70B3D59CD0001002)
)

// storageJoinRunner drives the join transaction through the storage adapter, as the composition root does.
type storageJoinRunner struct {
	adapter *adapters.EndpointSessionTransactionAdapter
}

func (r storageJoinRunner) Run(ctx context.Context, fn func(JoinTx) error) error {
	return r.adapter.Run(ctx, func(tx adapters.EndpointSessionOps) error { return fn(tx) })
}

type storagePreparationRunner struct {
	adapter *adapters.DownlinkPreparationTransactionAdapter
}

func (r storagePreparationRunner) Run(ctx context.Context, fn func(CommandPreparationTx) error) error {
	return r.adapter.Run(ctx, func(tx adapters.DownlinkPreparationOps) error { return fn(tx) })
}

type noDefinition struct{}

func (noDefinition) ResolveForReading(context.Context, int64, *models.EndPoint) (*models.Blueprint, error) {
	return nil, nil
}

// joinHoldFixture is an endpoint on the new rules with two stations that each have a session.
type joinHoldFixture struct {
	db         *postgres.DB
	endpointID int64
	carrier    int64
	other      int64
	joins      *JoinReservationStore
	preparer   *CommandPreparer
}

func newJoinHoldFixture(t *testing.T) *joinHoldFixture {
	t.Helper()
	if testing.Short() {
		t.Skip("Skipping integration test in short mode")
	}
	db, cleanup := teststore.Setup(t)
	t.Cleanup(cleanup)
	ctx := testutil.TestContext()
	f := &joinHoldFixture{db: db, endpointID: seedConcurrentAttachEndpoint(t, db, nil)}
	_, err := db.Exec(ctx, `UPDATE endpoints SET rules_status = 'active' WHERE id = $1`, f.endpointID)
	require.NoError(t, err)
	f.carrier = seedStationSession(t, db, joinHoldStationEUI)
	f.other = seedStationSession(t, db, joinHoldOtherEUI)
	f.joins, err = NewJoinReservations(storageJoinRunner{adapters.NewEndpointSessionTransactionAdapter(db)}, noPrimaryStation{},
		&stubKeyUse{}, clock.SystemClock{}, logger.NewNop())
	require.NoError(t, err)
	repositories := postgres.NewRepositories(db)
	f.preparer, err = NewCommandPreparer(repositories.Endpoints, noDefinition{},
		storagePreparationRunner{adapters.NewDownlinkPreparationTransactionAdapter(db)}, WindowTiming{}, time.Now)
	require.NoError(t, err)
	return f
}

func seedStationSession(t *testing.T, db *postgres.DB, eui uint64) int64 {
	t.Helper()
	ctx := testutil.TestContext()
	var stationID, sessionID int64
	require.NoError(t, db.QueryRow(ctx, `INSERT INTO basestations (bs_eui, name, tenant_id, connection_type, service_center_url)
		VALUES ($1, 'bs', $2, 'bssci', 'kilocenter.local:5000') RETURNING id`, mioty.EUI64Bytes(eui), concurrentAttachTenant).Scan(&stationID))
	require.NoError(t, db.QueryRow(ctx, `INSERT INTO basestation_sessions (basestation_id, tenant_id) VALUES ($1, $2) RETURNING id`,
		stationID, concurrentAttachTenant).Scan(&sessionID))
	return sessionID
}

// join reserves the endpoint's join at the carrier and completes it, as the station's attach complete does.
func (f *joinHoldFixture) join(t *testing.T) {
	t.Helper()
	ctx := testutil.TestContext()
	require.NoError(t, f.joins.ReserveJoin(ctx, bssci.JoinReservation{
		Record: overTheAirAttachRecord(f.endpointID, concurrentAttachCnt), BaseStationSessionID: f.carrier, OperationID: joinHoldOperationID,
	}))
	completed, err := f.joins.CompleteJoin(ctx, bssci.JoinCompletion{
		TenantID: concurrentAttachTenant, EndpointID: f.endpointID, BaseStationSessionID: f.carrier, OperationID: joinHoldOperationID,
	})
	require.NoError(t, err)
	require.True(t, completed)
}

func (f *joinHoldFixture) queueAcknowledgment(t *testing.T) {
	t.Helper()
	_, err := f.db.Exec(testutil.TestContext(), `
		INSERT INTO downlink_queue (ep_eui, tenant_id, payload, priority, status, organization_id, format, dl_rx_stat_qry, earliest_at, latest_at)
		VALUES ($1, $2, '\x', 1, 'pending', gen_random_uuid(), 0, false, now(), now() + interval '1 hour')`,
		mioty.EUI64Bytes(concurrentAttachEUI), concurrentAttachTenant)
	require.NoError(t, err)
}

func (f *joinHoldFixture) prepareAt(t *testing.T, session int64, station uint64) *PreparedCommand {
	t.Helper()
	prepared, err := f.preparer.Prepare(testutil.TestContext(), PrepareRequest{
		TenantID: concurrentAttachTenant, EpEUI: concurrentAttachEUI, StationID: station, StationSessionID: session,
	})
	require.NoError(t, err)
	return prepared
}

func (f *joinHoldFixture) holdReason(t *testing.T) string {
	t.Helper()
	var reason *string
	require.NoError(t, f.db.QueryRow(testutil.TestContext(), `SELECT hold_reason FROM downlink_queue`).Scan(&reason))
	if reason == nil {
		return ""
	}
	return *reason
}

// A command that waits after a radio join leaves the station that carried the join: that station answered the
// join, so it holds the endpoint's new session, and nothing else would ever tell the service center so.
func TestACommandAfterARadioJoinGoesOutAtTheStationThatCarriedIt(t *testing.T) {
	f := newJoinHoldFixture(t)
	f.join(t)
	f.queueAcknowledgment(t)

	prepared := f.prepareAt(t, f.carrier, joinHoldStationEUI)

	require.NotNil(t, prepared, "the carrier holds the new session; the command waited as %q", f.holdReason(t))
	assert.Equal(t, f.endpointID, prepared.Attempt.EndpointID)
}

// A station that did not carry the join holds nothing until the propagate reaches it.
func TestACommandAfterARadioJoinWaitsAtAStationThatHasNotConfirmedTheSession(t *testing.T) {
	f := newJoinHoldFixture(t)
	f.join(t)
	f.queueAcknowledgment(t)

	assert.Nil(t, f.prepareAt(t, f.other, joinHoldOtherEUI))
	assert.Equal(t, string(models.HoldStationUnclear), f.holdReason(t))
}
