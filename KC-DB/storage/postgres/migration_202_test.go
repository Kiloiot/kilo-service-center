package postgres

import (
	"database/sql"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// validateEndpointActivation: migration 000202 starts every endpoint on the
// previous rules and keeps the approval with the endpoint's own tenant.
func validateEndpointActivation(t *testing.T, db *sql.DB) {
	var tenantID, otherTenantID, endpointID int64
	require.NoError(t, db.QueryRow(`INSERT INTO tenants (name) VALUES ('activation-tenant') RETURNING id`).Scan(&tenantID))
	require.NoError(t, db.QueryRow(`INSERT INTO tenants (name) VALUES ('activation-other-tenant') RETURNING id`).Scan(&otherTenantID))
	require.NoError(t, db.QueryRow(`INSERT INTO endpoints (ep_eui, name, tenant_id, owner_tenant_id) VALUES ($1, 'activation-endpoint', $2, $2) RETURNING id`,
		[]byte{0x70, 0xB3, 0xD5, 0x67, 0x70, 0xAA, 0x02, 0x03}, tenantID).Scan(&endpointID))

	var setup, session int64
	var keyStatus, rules string
	require.NoError(t, db.QueryRow(`SELECT setup_number, session_number, application_key_status, rules_status FROM endpoints WHERE id = $1`,
		endpointID).Scan(&setup, &session, &keyStatus, &rules))
	assert.Equal(t, []any{int64(1), int64(0), "not_set", "previous"}, []any{setup, session, keyStatus, rules})

	for column, value := range map[string]any{"setup_number": 0, "session_number": -1, "application_key_status": "lost", "rules_status": "newer"} {
		_, err := db.Exec(`UPDATE endpoints SET `+column+` = $2 WHERE id = $1`, endpointID, value) // #nosec G202 -- fixed column names
		assert.Error(t, err, column)
	}

	const approve = `INSERT INTO endpoint_activations (endpoint_id, tenant_id, setup_number, session_number, approved_by, approved_at)
		VALUES ($1, $2, 1, 0, 'admin', NOW())`
	_, err := db.Exec(approve, endpointID, otherTenantID)
	assert.Error(t, err, "another tenant")
	_, err = db.Exec(approve, endpointID, tenantID)
	require.NoError(t, err)
	_, err = db.Exec(`DELETE FROM endpoints WHERE id = $1`, endpointID)
	require.NoError(t, err)
	var left int
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM endpoint_activations WHERE endpoint_id = $1`, endpointID).Scan(&left))
	assert.Zero(t, left, "the approval goes with the endpoint")
}
