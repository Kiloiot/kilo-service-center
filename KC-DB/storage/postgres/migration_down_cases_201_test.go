package postgres

import (
	"testing"

	"github.com/jmoiron/sqlx"
	"github.com/stretchr/testify/require"
)

func init() {
	registerDownCase(201, downCase{
		losses: []downLoss{
			{"a used packet counter", func(t *testing.T, db *sqlx.DB) {
				id := seedEndpoint(t, db, "loss-counter", 1, "", "")
				_, err := db.Exec(`INSERT INTO application_packet_counters (endpoint_id, tenant_id, counter_kind, key_check, counter, packet_cnt, rx_time)
					SELECT id, tenant_id, 'application', decode(repeat('ab', 32), 'hex'), 5, 5, 1 FROM endpoints WHERE id = $1`, id)
				require.NoError(t, err)
			}},
			{"an application session key", func(t *testing.T, db *sqlx.DB) {
				id := seedEndpoint(t, db, "loss-chain", 2, "", "")
				_, err := db.Exec(`INSERT INTO application_session_keys (endpoint_id, tenant_id, app_key_check, attach_cnt, session_key)
					SELECT id, tenant_id, decode(repeat('cd', 32), 'hex'), 1, '\x0102'::bytea FROM endpoints WHERE id = $1`, id)
				require.NoError(t, err)
			}},
		},
		resetLosses: `DELETE FROM endpoints WHERE name LIKE 'loss-%'`,
		keep: func(t *testing.T, db *sqlx.DB) {
			seedEndpoint(t, db, "keep-one", 3, "", "")
			seedEndpoint(t, db, "keep-two", 4, "", "")
		},
		kept: `SELECT id, ep_eui, name, tenant_id FROM endpoints ORDER BY id`,
	})
}
