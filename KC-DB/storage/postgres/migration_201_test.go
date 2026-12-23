package postgres

import (
	"database/sql"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// validateApplicationLayerState: migration 000201 keeps the application
// session key and packet counter of each endpoint, removed with the endpoint.
func validateApplicationLayerState(t *testing.T, db *sql.DB) {
	validateApplicationLayerStateTenant(t, db)
	for table, columns := range map[string][]string{
		"application_session_keys":    {"endpoint_id", "tenant_id", "app_key_check", "attach_cnt", "session_key", "created_at", "updated_at"},
		"application_packet_counters": {"endpoint_id", "tenant_id", "counter_kind", "app_key_check", "counter", "packet_cnt", "rx_time", "created_at", "updated_at"},
	} {
		for _, column := range columns {
			var nullable string
			require.NoError(t, db.QueryRow(`SELECT is_nullable FROM information_schema.columns
				WHERE table_name = $1 AND column_name = $2`, table, column).Scan(&nullable), "%s.%s", table, column)
			assert.Equal(t, "NO", nullable, "%s.%s", table, column)
		}
		var deleteRule string
		require.NoError(t, db.QueryRow(`SELECT rc.delete_rule
			FROM information_schema.referential_constraints rc
			JOIN information_schema.key_column_usage k ON k.constraint_name = rc.constraint_name
			WHERE k.table_name = $1 AND k.column_name = 'endpoint_id'`, table).Scan(&deleteRule), table)
		assert.Equal(t, "CASCADE", deleteRule, table)
	}
}

// validateApplicationLayerStateTenant: the state of an endpoint carries the endpoint's own tenant.
func validateApplicationLayerStateTenant(t *testing.T, db *sql.DB) {
	var tenantID, otherTenantID, endpointID int64
	require.NoError(t, db.QueryRow(`INSERT INTO tenants (name) VALUES ('al-tenant') RETURNING id`).Scan(&tenantID))
	require.NoError(t, db.QueryRow(`INSERT INTO tenants (name) VALUES ('al-other-tenant') RETURNING id`).Scan(&otherTenantID))
	require.NoError(t, db.QueryRow(`INSERT INTO endpoints (ep_eui, name, tenant_id, owner_tenant_id) VALUES ($1, 'al-endpoint', $2, $2) RETURNING id`,
		[]byte{0x70, 0xB3, 0xD5, 0x67, 0x70, 0xAA, 0x02, 0x01}, tenantID).Scan(&endpointID))
	check := make([]byte, 32)

	_, err := db.Exec(`INSERT INTO application_packet_counters (endpoint_id, tenant_id, counter_kind, app_key_check, counter, packet_cnt, rx_time)
		VALUES ($1, $2, 'network', $3, 1, 1, 1)`, endpointID, tenantID, check)
	assert.NoError(t, err, "the endpoint's own tenant")
	_, err = db.Exec(`INSERT INTO application_packet_counters (endpoint_id, tenant_id, counter_kind, app_key_check, counter, packet_cnt, rx_time)
		VALUES ($1, $2, 'application', $3, 1, 1, 1)`, endpointID, otherTenantID, check)
	assert.Error(t, err, "another tenant")
	_, err = db.Exec(`INSERT INTO application_session_keys (endpoint_id, tenant_id, app_key_check, attach_cnt, session_key)
		VALUES ($1, $2, $3, 1, $4)`, endpointID, otherTenantID, check, check)
	assert.Error(t, err, "another tenant")
	_, err = db.Exec(`INSERT INTO application_packet_counters (endpoint_id, tenant_id, counter_kind, app_key_check, counter, packet_cnt, rx_time)
		VALUES ($1, $2, 'other', $3, 1, 1, 1)`, endpointID, tenantID, check)
	assert.Error(t, err, "an unknown counter kind")
}
