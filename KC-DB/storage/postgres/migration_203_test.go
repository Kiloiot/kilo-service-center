package postgres

import (
	"database/sql"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// validatePendingJoins: migration 000203 allows one reservation per endpoint,
// keeps its key only while it is reserved, and removes it with the endpoint.
func validatePendingJoins(t *testing.T, db *sql.DB) {
	var tenantID, endpointID int64
	require.NoError(t, db.QueryRow(`INSERT INTO tenants (name) VALUES ('pending-join-tenant') RETURNING id`).Scan(&tenantID))
	require.NoError(t, db.QueryRow(`INSERT INTO endpoints (ep_eui, name, tenant_id, owner_tenant_id) VALUES ($1, 'pending-join-endpoint', $2, $2) RETURNING id`,
		[]byte{0x70, 0xB3, 0xD5, 0x67, 0x70, 0xAA, 0x03, 0x01}, tenantID).Scan(&endpointID))

	const reserve = `INSERT INTO pending_joins (tenant_id, endpoint_id, setup_number, attach_cnt, basestation_session_id, operation_id,
		status, session_key, attach_record, reserved_at, ended_at) VALUES ($1, $2, 1, $3, 7, $4, $5, $6, '{}', NOW(), $7)`
	key := []byte("sealed-key")
	_, err := db.Exec(reserve, tenantID, endpointID, 1, 1, "reserved", key, nil)
	require.NoError(t, err)
	_, err = db.Exec(reserve, tenantID, endpointID, 2, 2, "reserved", key, nil)
	assert.Error(t, err, "one reservation per endpoint")
	_, err = db.Exec(reserve, tenantID, endpointID, 3, 3, "completed", key, "2026-01-01T00:00:00Z")
	assert.Error(t, err, "an ended join keeps no key")
	_, err = db.Exec(reserve, tenantID, endpointID, 16777216, 4, "cancelled", nil, "2026-01-01T00:00:00Z")
	assert.Error(t, err, "attach counter has 24 bits")
	_, err = db.Exec(reserve, tenantID, endpointID, 3, 3, "completed", nil, "2026-01-01T00:00:00Z")
	require.NoError(t, err)

	_, err = db.Exec(`DELETE FROM endpoints WHERE id = $1`, endpointID)
	require.NoError(t, err)
	var left int
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM pending_joins WHERE endpoint_id = $1`, endpointID).Scan(&left))
	assert.Zero(t, left, "the joins go with the endpoint")
}
