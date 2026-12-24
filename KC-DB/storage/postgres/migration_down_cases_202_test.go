package postgres

import (
	"testing"

	"github.com/jmoiron/sqlx"
	"github.com/stretchr/testify/require"
)

// seedEndpoint inserts a tenant's endpoint with the given extra columns and returns its id.
func seedEndpoint(t *testing.T, db *sqlx.DB, name string, eui byte, columns, values string) int64 {
	t.Helper()
	tenantID := scalar[int64](t, db, `INSERT INTO tenants (name) VALUES ($1) RETURNING id`, name+"-tenant")
	query := `INSERT INTO endpoints (ep_eui, name, tenant_id, owner_tenant_id` + columns + `) VALUES ($1, $2, $3, $3` + values + `) RETURNING id`
	return scalar[int64](t, db, query, []byte{0x70, 0xB3, 0xD5, 0x67, 0x70, 0xAA, 0x0E, eui}, name, tenantID)
}

func init() {
	registerDownCase(202, downCase{
		losses: []downLoss{
			{"an endpoint on the new rules", func(t *testing.T, db *sqlx.DB) {
				seedEndpoint(t, db, "loss-active", 1, ", rules_status", ", 'active'")
			}},
			{"an endpoint that is draining", func(t *testing.T, db *sqlx.DB) {
				id := seedEndpoint(t, db, "loss-draining", 2, ", rules_status", ", 'draining'")
				_, err := db.Exec(`INSERT INTO endpoint_activations (endpoint_id, tenant_id, setup_number, session_number, approved_by, approved_at)
					SELECT id, tenant_id, 1, 0, 'admin', NOW() FROM endpoints WHERE id = $1`, id)
				require.NoError(t, err)
			}},
			{"an approval", func(t *testing.T, db *sqlx.DB) {
				id := seedEndpoint(t, db, "loss-approval", 3, "", "")
				_, err := db.Exec(`INSERT INTO endpoint_activations (endpoint_id, tenant_id, setup_number, session_number, approved_by, approved_at)
					SELECT id, tenant_id, 1, 0, 'admin', NOW() FROM endpoints WHERE id = $1`, id)
				require.NoError(t, err)
			}},
			{"an erased application key", func(t *testing.T, db *sqlx.DB) {
				seedEndpoint(t, db, "loss-erased", 4, ", application_key_status", ", 'needs_new_key'")
			}},
		},
		resetLosses: `DELETE FROM endpoints WHERE name LIKE 'loss-%'`,
		keep: func(t *testing.T, db *sqlx.DB) {
			id := seedEndpoint(t, db, "keep-attached", 7, ", app_key, nwk_key, session_number, setup_number", ", decode('00112233445566778899aabbccddeeff', 'hex'), decode('ffeeddccbbaa99887766554433221100', 'hex'), 4, 3")
			_, err := db.Exec(`INSERT INTO endpoint_sessions (endpoint_id, tenant_id, session_id, attach_cnt, status, started_at, last_activity_at)
				SELECT id, tenant_id, gen_random_uuid(), 1, 'active', NOW(), NOW() FROM endpoints WHERE id = $1`, id)
			require.NoError(t, err)
			seedEndpoint(t, db, "keep-plain", 8, "", "")
		},
		kept: `SELECT id, ep_eui, name, tenant_id, nwk_key, app_key, pre_attach FROM endpoints ORDER BY id`,
	})
}
