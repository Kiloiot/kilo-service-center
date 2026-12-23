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
	for table, columns := range map[string][]string{
		"application_session_keys":    {"endpoint_id", "tenant_id", "app_key_check", "attach_cnt", "session_key", "created_at", "updated_at"},
		"application_packet_counters": {"endpoint_id", "tenant_id", "app_key_check", "app_packet_cnt", "packet_cnt", "rx_time", "created_at", "updated_at"},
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
