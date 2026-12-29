package postgres

import (
	"testing"

	"github.com/jmoiron/sqlx"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Kiloiot/kilo-service-center/pkg/testutil"
)

// seedOrdinaryOperation does what a running installation on the previous rules does: a join, a key change,
// readings that use packet numbers, a plain command sent and acknowledged, and a delivery that is done.
func seedOrdinaryOperation(t *testing.T, db *sqlx.DB) {
	t.Helper()
	joined := seedEndpoint(t, db, "ordinary-joined", 0x91, ", session_number, setup_number", ", 7, 4")
	tenantID := tenantOfEndpoint(t, db, joined)
	mustExec(t, db, `INSERT INTO endpoint_sessions (endpoint_id, tenant_id, session_id, attach_cnt, status, started_at, last_activity_at)
		VALUES ($1, $2, gen_random_uuid(), 7, 'active', NOW(), NOW())`, joined, tenantID)
	mustExec(t, db, `INSERT INTO pending_joins (tenant_id, endpoint_id, setup_number, attach_cnt, basestation_session_id, operation_id,
		status, attach_record, reserved_at, ended_at) VALUES ($1, $2, 4, 7, 1, 1, 'completed', '{}', NOW(), NOW())`, tenantID, joined)
	seedUsedNumber(t, db, joined, 11)
	seedOlderNetworkCounter(t, db, joined, 11)
	mustExec(t, db, `INSERT INTO uplink_transmissions (reading_id, tenant_id, endpoint_id, ep_eui, setup_number, session_number, packet_cnt,
		first_arrival_at, decide_at, status, settled_at) SELECT gen_random_uuid(), tenant_id, id, ep_eui, 4, 7, 11, NOW(), NOW(), 'settled', NOW() FROM endpoints WHERE id = $1`, joined)

	unsigned := seedEndpoint(t, db, "ordinary-unsigned", 0x92, "", "")
	seedUsedNumber(t, db, unsigned, 30)

	seedOlderCounter(t, db, joined, "application", 12)
	station := seedStationSession(t, db, tenantID, 0x94)
	mustExec(t, db, `INSERT INTO station_attachments (basestation_session_id, ep_eui, tenant_id, endpoint_id, decision, decided_at, setup_number, session_number, confirmed_at)
		SELECT $1, ep_eui, tenant_id, id, 'attached', NOW(), 4, 7, NOW() FROM endpoints WHERE id = $2`, station, joined)

	seedDownlinkAttempt(t, db, "ordinary-plain", 0x93, "settled", false)
	seedMessageWithDelivery(t, db, newTenant(t, db), "delivered")
}

func TestOrdinaryOperationOnThePreviousRulesNeverBlocksAStepBackTo201(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping migration test in short mode")
	}
	versions, err := shippedMigrationVersions()
	require.NoError(t, err)
	newest := versions[len(versions)-1]
	runner, db, cleanup := migratedRunner(t, newest)
	defer cleanup()
	seedOrdinaryOperation(t, db)
	ctx := testutil.TestContext()

	_, err = runner.CheckDownTo(ctx, DownRequest{To: 201})
	require.NoError(t, err, "a check that refuses ordinary operation would block every step back")
	reached, err := runner.DownTo(ctx, DownRequest{To: 201})
	require.NoError(t, err)
	assert.Equal(t, uint(201), reached)
}

func TestSteppingBackRebuildsTheNumbersOfEndpointsOnThePreviousRules(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping migration test in short mode")
	}
	runner, db, cleanup := migratedRunner(t, 202)
	defer cleanup()
	ctx := testutil.TestContext()
	joined := seedEndpoint(t, db, "rebuild-joined", 0xA1, ", session_number, setup_number", ", 4, 3")
	mustExec(t, db, `INSERT INTO endpoint_sessions (endpoint_id, tenant_id, session_id, attach_cnt, status, started_at, last_activity_at)
		SELECT id, tenant_id, gen_random_uuid(), 4, 'active', NOW(), NOW() FROM endpoints WHERE id = $1`, joined)
	ended := seedEndpoint(t, db, "rebuild-ended", 0xA2, ", session_number, setup_number", ", 2, 2")

	_, err := runner.DownTo(ctx, DownRequest{To: 201})
	require.NoError(t, err)
	_, err = runner.RunTo(ctx, 202)
	require.NoError(t, err)

	assert.EqualValues(t, 1, scalar[int64](t, db, `SELECT session_number FROM endpoints WHERE id = $1`, joined), "an active session counts as one")
	assert.EqualValues(t, 0, scalar[int64](t, db, `SELECT session_number FROM endpoints WHERE id = $1`, ended))
	assert.EqualValues(t, 1, scalar[int64](t, db, `SELECT setup_number FROM endpoints WHERE id = $1`, joined))
}
