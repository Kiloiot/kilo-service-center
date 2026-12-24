package postgres

import (
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func (h *migrationHarness) seedTransmission(tenantID, endpointID int64, packetCnt int, status string) {
	h.t.Helper()
	settled := "NULL"
	if status != "open" {
		settled = "NOW()"
	}
	h.exec(`INSERT INTO uplink_transmissions (reading_id, tenant_id, endpoint_id, ep_eui, setup_number, session_number, packet_cnt,
		first_arrival_at, decide_at, status, settled_at)
		VALUES ($1, $2, $3, (SELECT ep_eui FROM endpoints WHERE id = $3), 1, 0, $4, NOW(), NOW() + interval '500 milliseconds', $5, `+settled+`)`,
		uuid.New(), tenantID, endpointID, packetCnt, status)
}

func TestMigration204HoldsOneRecordPerTransmission(t *testing.T) {
	h := newMigrationHarness(t)
	h.migrateTo(202)
	tenantID, basestationID := h.seedTenantAndBaseStation("70b3d59cd000a204")
	endpointID := h.seedEndpoint(tenantID, "70b3d5677011a204", "attached", nil)
	sessionID := h.seedSession(tenantID, basestationID)

	h.migrateTo(204)

	h.seedTransmission(tenantID, endpointID, 7, "open")
	h.seedTransmission(tenantID, endpointID, 7, "settled")
	_, err := h.db.Exec(`INSERT INTO uplink_transmissions (reading_id, tenant_id, endpoint_id, ep_eui, setup_number, session_number, packet_cnt,
		first_arrival_at, decide_at, status) VALUES ($1, $2, $3, (SELECT ep_eui FROM endpoints WHERE id = $3), 1, 0, 8, NOW(), NOW() - interval '1 second', 'open')`,
		uuid.New(), tenantID, endpointID)
	assert.ErrorContains(t, err, "uplink_transmissions_decide_after_arrival")

	var transmissionID int64
	require.NoError(t, h.db.QueryRow(`SELECT id FROM uplink_transmissions WHERE status = 'open'`).Scan(&transmissionID))
	const candidate = `INSERT INTO uplink_candidates (transmission_id, tenant_id, content_hash, user_data, check_status, is_winner, bs_eui, op_id,
		rx_time, snr, rssi, is_dl_open, is_response_exp, is_dl_ack, arrived_at, station_session_id)
		VALUES ($1, $2, decode(repeat('ab', 32), 'hex'), '\x01', 'unsigned', $3, decode('70b3d59cd000a204', 'hex'), 1, 1, 1, -80, false, false, false, NOW(), $4)`
	h.exec(candidate, transmissionID, tenantID, true, sessionID)
	_, err = h.db.Exec(candidate, transmissionID, tenantID, true, sessionID)
	assert.ErrorContains(t, err, "idx_uplink_candidates_winner", "one winner per transmission")
	h.exec(candidate, transmissionID, tenantID, false, sessionID)

	h.exec(`INSERT INTO station_operation_results (station_session_id, op_id, tenant_id, reading_id, answered_at) VALUES ($1, 1, $2, $3, NOW())`,
		sessionID, tenantID, uuid.New())
	_, err = h.db.Exec(`INSERT INTO station_operation_results (station_session_id, op_id, tenant_id, reading_id, answered_at) VALUES ($1, 1, $2, $3, NOW())`,
		sessionID, tenantID, uuid.New())
	assert.Error(t, err, "one answer per station session and operation")

	h.exec(`INSERT INTO packet_counter_states (tenant_id, endpoint_id, counter_kind, setup_number, session_number, history_status, updated_at)
		VALUES ($1, $2, 'network', 1, 0, 'empty', NOW())`, tenantID, endpointID)
	_, err = h.db.Exec(`INSERT INTO packet_counter_states (tenant_id, endpoint_id, counter_kind, setup_number, session_number, history_status, updated_at)
		VALUES ($1, $2, 'network', 1, 1, 'lost', NOW())`, tenantID, endpointID)
	assert.Error(t, err, "history is empty, known or unknown")
	_, err = h.db.Exec(`INSERT INTO used_packet_counters (tenant_id, endpoint_id, setup_number, session_number, block_index, bitmap)
		VALUES ($1, $2, 1, 0, 0, '\x00')`, tenantID, endpointID)
	assert.Error(t, err, "a block is one bitmap of 1,024 numbers")

	h.exec(`UPDATE basestation_sessions SET status = 'terminated' WHERE id = $1`, sessionID)
	h.exec(`DELETE FROM basestation_sessions WHERE id = $1`, sessionID)
	assert.Zero(t, h.queryInt(`SELECT count(*) FROM station_operation_results`), "the answer goes with its session")
	assert.Equal(t, int64(2), h.queryInt(`SELECT count(*) FROM uplink_candidates WHERE station_session_id IS NULL`), "the evidence stays")

	h.exec(`UPDATE endpoints SET rules_status = 'active' WHERE id = $1`, endpointID)
	h.stepDownRefused(204, "packet counters would be lost")
	h.exec(`UPDATE endpoints SET rules_status = 'previous' WHERE id = $1`, endpointID)
	h.stepDownRefused(204, "readings still wait for their decision")
	h.exec(`DELETE FROM uplink_transmissions WHERE status = 'open'`)
	h.stepDown()
	assert.False(t, h.tableExists("uplink_transmissions"))
	assert.False(t, h.tableExists("packet_counter_states"))
	h.migrateTo(204)
}

// stepDownRefused runs the downgrade of the migration last applied, which must abort on its data guard.
func (h *migrationHarness) stepDownRefused(applied int, fragment string) {
	h.t.Helper()
	err := h.m.Steps(-1)
	require.Error(h.t, err)
	assert.Contains(h.t, err.Error(), fragment)
	require.NoError(h.t, h.m.Force(applied))
}

func TestMigration205CarriesTheSessionAndTheExactText(t *testing.T) {
	h := newMigrationHarness(t)
	h.migrateTo(204)
	tenantID, _ := h.seedTenantAndBaseStation("70b3d59cd000a205")
	kept := h.seedMessage(tenantID, "messages", "7")
	h.exec(`INSERT INTO message_delivery_outbox (message_id, channel, owner_tenant_id) VALUES ($1, 'mqtt', $2)`, kept, tenantID)

	h.migrateTo(205)

	for _, table := range []string{"messages", "messages_archive"} {
		id := h.seedMessage(tenantID, table, "8")
		h.exec(`UPDATE `+table+` SET session_number = 2, decoded_payload_exact = $2 WHERE id = $1`, id, `{"a":"x\u0000"}`)
		_, err := h.db.Exec(`UPDATE `+table+` SET session_number = -1 WHERE id = $1`, id)
		assert.Error(t, err, table)
		h.exec(`DELETE FROM `+table+` WHERE id = $1`, id)
	}
	assert.Zero(t, h.queryInt(`SELECT count(*) FROM message_delivery_outbox WHERE is_reading_identity`), "a row queued before keeps the old form")

	id := h.seedMessage(tenantID, "messages", "9")
	h.exec(`UPDATE messages SET decoded_payload_exact = '{"a":"x\u0000"}' WHERE id = $1`, id)
	h.stepDownRefused(205, "previous release cannot rebuild it")
	h.exec(`UPDATE messages SET decoded_payload_exact = NULL WHERE id = $1`, id)
	h.stepDown()
	assert.False(t, h.columnExists("messages", "session_number"))
	assert.False(t, h.columnExists("message_delivery_outbox", "is_reading_identity"))
	h.migrateTo(205)
}
