package postgres

import (
	"fmt"
	"testing"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"github.com/stretchr/testify/require"
)

func mustExec(t *testing.T, db *sqlx.DB, query string, args ...any) {
	t.Helper()
	_, err := db.Exec(query, args...)
	require.NoError(t, err)
}

func tenantOfEndpoint(t *testing.T, db *sqlx.DB, endpointID int64) int64 {
	t.Helper()
	return scalar[int64](t, db, `SELECT tenant_id FROM endpoints WHERE id = $1`, endpointID)
}

// seedStationSession inserts a base station of the endpoint's tenant with one session and returns the session id.
func seedStationSession(t *testing.T, db *sqlx.DB, tenantID int64, eui byte) int64 {
	t.Helper()
	station := scalar[int64](t, db, `INSERT INTO basestations (tenant_id, bs_eui, name, connection_type, service_center_url)
		VALUES ($1, $2, $3, 'bssci', 'bssci://test') RETURNING id`, tenantID, []byte{0x70, 0xB3, 0xD5, 0x9C, 0xD0, 0, 0x0E, eui}, fmt.Sprintf("loss-station-%d", eui))
	return scalar[int64](t, db, `INSERT INTO basestation_sessions (basestation_id, tenant_id, sn_bs_uuid, sn_sc_uuid, sn_bs_op_id, sn_sc_op_id,
		status, remote_addr, can_resume, encoding, started_at)
		VALUES ($1, $2, decode(repeat('01', 16), 'hex'), decode(repeat('02', 16), 'hex'), 0, 0, 'active', '127.0.0.1', false, 'msgpack', NOW()) RETURNING id`, station, tenantID)
}

func init() {
	registerDownCase(203, downCase{
		losses: []downLoss{
			{"an open join", func(t *testing.T, db *sqlx.DB) {
				id := seedEndpoint(t, db, "loss-203-join", 0x31, "", "")
				mustExec(t, db, `INSERT INTO pending_joins (tenant_id, endpoint_id, setup_number, attach_cnt, basestation_session_id, operation_id,
					status, session_key, attach_record, reserved_at) VALUES ($1, $2, 1, 1, 1, 1, 'reserved', '\x01', '{}', NOW())`, tenantOfEndpoint(t, db, id), id)
			}},
		},
		resetLosses: `DELETE FROM endpoints WHERE name LIKE 'loss-%'`,
		keep: func(t *testing.T, db *sqlx.DB) {
			id := seedEndpoint(t, db, "keep-203-attached", 0x33, ", session_number", ", 5")
			mustExec(t, db, `INSERT INTO endpoint_sessions (endpoint_id, tenant_id, session_id, attach_cnt, status, started_at, last_activity_at)
				SELECT id, tenant_id, gen_random_uuid(), 1, 'active', NOW(), NOW() FROM endpoints WHERE id = $1`, id)
			mustExec(t, db, `INSERT INTO pending_joins (tenant_id, endpoint_id, setup_number, attach_cnt, basestation_session_id, operation_id,
				status, attach_record, reserved_at, ended_at) VALUES ($1, $2, 1, 1, 1, 1, 'completed', '{}', NOW(), NOW())`, tenantOfEndpoint(t, db, id), id)
			seedEndpoint(t, db, "keep-203-plain", 0x34, "", "")
		},
		kept: `SELECT id, ep_eui, name, tenant_id FROM endpoints ORDER BY id`,
	})

	registerDownCase(204, downCase{
		losses: []downLoss{
			{"an endpoint on the new rules", func(t *testing.T, db *sqlx.DB) {
				seedEndpoint(t, db, "loss-204-active", 0x41, ", rules_status", ", 'active'")
			}},
			{"a reading that waits for its decision", func(t *testing.T, db *sqlx.DB) {
				id := seedEndpoint(t, db, "loss-204-open", 0x42, "", "")
				mustExec(t, db, `INSERT INTO uplink_transmissions (reading_id, tenant_id, endpoint_id, ep_eui, setup_number, session_number, packet_cnt,
					first_arrival_at, decide_at, status) SELECT $1, tenant_id, id, ep_eui, 1, 0, 1, NOW(), NOW(), 'open' FROM endpoints WHERE id = $2`, uuid.New(), id)
			}},
			{"an acknowledgment that waits for its command's result", func(t *testing.T, db *sqlx.DB) {
				id := seedEndpoint(t, db, "loss-204-ack", 0x49, "", "")
				mustExec(t, db, `INSERT INTO uplink_transmissions (reading_id, tenant_id, endpoint_id, ep_eui, setup_number, session_number, packet_cnt,
					first_arrival_at, decide_at, status, settled_at, ack_channels)
					SELECT $1, tenant_id, id, ep_eui, 1, 0, 1, NOW(), NOW(), 'settled', NOW(), '{mqtt}' FROM endpoints WHERE id = $2`, uuid.New(), id)
			}},
			{"a station answer for an operation that has not completed", func(t *testing.T, db *sqlx.DB) {
				id := seedEndpoint(t, db, "loss-204-answer", 0x43, "", "")
				tenantID := tenantOfEndpoint(t, db, id)
				session := seedStationSession(t, db, tenantID, 0x43)
				mustExec(t, db, `INSERT INTO station_operation_results (station_session_id, op_id, tenant_id, reading_id, answered_at)
					VALUES ($1, 1, $2, $3, NOW())`, session, tenantID, uuid.New())
			}},
			{"a used network counter above the one the older table holds", func(t *testing.T, db *sqlx.DB) {
				id := seedEndpoint(t, db, "loss-204-counter", 0x44, "", "")
				seedUsedNumber(t, db, id, 9)
				seedOlderNetworkCounter(t, db, id, 5)
			}},
		},
		resetLosses: `DELETE FROM uplink_transmissions;
			DELETE FROM station_operation_results;
			DELETE FROM used_packet_counters;
			DELETE FROM application_packet_counters;
			DELETE FROM basestation_sessions;
			DELETE FROM basestations;
			DELETE FROM endpoints WHERE name LIKE 'loss-%'`,
		keep: func(t *testing.T, db *sqlx.DB) {
			id := seedEndpoint(t, db, "keep-204-attached", 0x45, "", "")
			for i, status := range []string{"settled", "unresolved"} {
				mustExec(t, db, `INSERT INTO uplink_transmissions (reading_id, tenant_id, endpoint_id, ep_eui, setup_number, session_number, packet_cnt,
					first_arrival_at, decide_at, status, settled_at) SELECT $1, tenant_id, id, ep_eui, 1, 0, $3, NOW(), NOW(), $4, NOW() FROM endpoints WHERE id = $2`,
					uuid.New(), id, i+1, status)
			}
			seedEndpoint(t, db, "keep-204-plain", 0x46, "", "")
			unsigned := seedEndpoint(t, db, "keep-204-unsigned", 0x48, "", "")
			seedUsedNumber(t, db, unsigned, 9)
		},
		keepProtected: func(t *testing.T, db *sqlx.DB) {
			covered := seedEndpoint(t, db, "keep-204-covered", 0x47, "", "")
			seedUsedNumber(t, db, covered, 9)
			seedOlderNetworkCounter(t, db, covered, 9)
		},
		kept: `SELECT id, ep_eui, name, tenant_id FROM endpoints ORDER BY id`,
	})

	registerDownCase(205, downCase{
		losses: []downLoss{
			{"exact decoded text in a message", func(t *testing.T, db *sqlx.DB) {
				mustExec(t, db, `INSERT INTO messages (id, tenant_id, ep_eui, bs_eui, op_id, packet_cnt, rx_time, rssi, snr, command_type,
					dl_open, response_exp, dl_ack, received_at, decoded_payload_exact)
					VALUES (gen_random_uuid(), `+fmt.Sprint(newTenant(t, db))+`, decode(repeat('05', 8), 'hex'), decode(repeat('06', 8), 'hex'), 0, 1, 1, -80, 10, 'ulData', false, false, false, NOW(), 'a')`)
			}},
			{"exact decoded text in an archived message", func(t *testing.T, db *sqlx.DB) {
				mustExec(t, db, `INSERT INTO messages_archive (tenant_id, op_id, ep_eui, bs_eui, rx_time, packet_cnt, snr, rssi, decoded_payload_exact)
					VALUES (`+fmt.Sprint(newTenant(t, db))+`, 1, decode(repeat('05', 8), 'hex'), decode(repeat('06', 8), 'hex'), 1, 1, 10, -80, 'a')`)
			}},
			{"a reading identity still owed to a receiver", func(t *testing.T, db *sqlx.DB) {
				seedMessageWithDelivery(t, db, newTenant(t, db), "pending")
			}},
		},
		resetLosses: `DELETE FROM message_delivery_outbox; DELETE FROM messages; DELETE FROM messages_archive`,
		keep: func(t *testing.T, db *sqlx.DB) {
			seedMessageWithDelivery(t, db, newTenant(t, db), "delivered")
			mustExec(t, db, `INSERT INTO messages_archive (tenant_id, op_id, ep_eui, bs_eui, rx_time, packet_cnt, snr, rssi)
				VALUES (`+fmt.Sprint(newTenant(t, db))+`, 1, decode(repeat('07', 8), 'hex'), decode(repeat('08', 8), 'hex'), 1, 1, 10, -80)`)
		},
		kept: `SELECT id, tenant_id, ep_eui, packet_cnt FROM messages ORDER BY id`,
	})

	registerDownCase(206, downCase{
		keepsEverything: true,
		keep: func(t *testing.T, db *sqlx.DB) {
			id := seedEndpoint(t, db, "keep-206-attached", 0xB1, "", "")
			tenantID := tenantOfEndpoint(t, db, id)
			session := seedStationSession(t, db, tenantID, 0xB1)
			mustExec(t, db, `INSERT INTO station_attachments (basestation_session_id, ep_eui, tenant_id, endpoint_id, decision, decided_at, setup_number, session_number, confirmed_at)
				SELECT $1, ep_eui, tenant_id, id, 'attached', NOW(), 1, 0, NOW() FROM endpoints WHERE id = $2`, session, id)
			mustExec(t, db, `UPDATE basestation_sessions SET synchronized_at = NOW() WHERE id = $1`, session)
		},
		kept: `SELECT id, ep_eui, name, tenant_id FROM endpoints ORDER BY id`,
	})

	registerDownCase(207, downCase{
		keepsEverything: true,
		keep: func(t *testing.T, db *sqlx.DB) {
			seedEndpoint(t, db, "keep-207-plain", 0xB2, "", "")
		},
		kept: `SELECT id, ep_eui, name, tenant_id FROM endpoints ORDER BY id`,
	})

	registerDownCase(208, downCase{
		losses: []downLoss{
			{"a used command counter", func(t *testing.T, db *sqlx.DB) {
				mustExec(t, db, `INSERT INTO application_key_counters (key_fingerprint, direction, last_number)
					VALUES (decode(repeat('ab', 32), 'hex'), 'downlink', 0)`)
			}},
			{"an application number a reading used", func(t *testing.T, db *sqlx.DB) {
				id := seedEndpoint(t, db, "loss-208-number", 0x84, "", "")
				seedOlderCounter(t, db, id, "application", 9)
				mustExec(t, db, `INSERT INTO application_key_counters (key_fingerprint, direction, last_number)
					VALUES (decode(repeat('ad', 32), 'hex'), 'uplink', 9)`)
			}},
			{"a protected command already sent", func(t *testing.T, db *sqlx.DB) {
				seedDownlinkAttempt(t, db, "loss-208-sent", 0x81, "settled", true)
			}},
			{"an attempt still open", func(t *testing.T, db *sqlx.DB) {
				seedDownlinkAttempt(t, db, "loss-208-open", 0x82, "prepared", false)
			}},
		},
		resetLosses: `DELETE FROM downlink_transmissions;
			DELETE FROM application_key_counters;
			DELETE FROM application_packet_counters;
			DELETE FROM downlink_queue WHERE que_id BETWEEN 9000 AND 9099;
			DELETE FROM endpoints WHERE name LIKE 'loss-%'`,
		keep: func(t *testing.T, db *sqlx.DB) {
			seedDownlinkAttempt(t, db, "keep-208-settled", 0x83, "settled", false)
		},
		keepProtected: func(t *testing.T, db *sqlx.DB) {
			id := seedEndpoint(t, db, "keep-208-protected", 0x85, "", "")
			seedOlderCounter(t, db, id, "application", 7)
		},
		kept: `SELECT id, ep_eui, payload, status FROM downlink_queue ORDER BY id`,
	})
}

func seedMessageWithDelivery(t *testing.T, db *sqlx.DB, tenantID int64, status string) {
	t.Helper()
	id := uuid.New()
	mustExec(t, db, `INSERT INTO messages (id, tenant_id, ep_eui, bs_eui, op_id, packet_cnt, rx_time, rssi, snr, command_type,
		dl_open, response_exp, dl_ack, received_at)
		VALUES ($1, $2, decode(repeat('09', 8), 'hex'), decode(repeat('0a', 8), 'hex'), 0, 1, 1, -80, 10, 'ulData', false, false, false, NOW())`, id, tenantID)
	mustExec(t, db, `INSERT INTO message_delivery_outbox (message_id, channel, owner_tenant_id, status, is_reading_identity)
		VALUES ($1, 'mqtt', $2, $3, TRUE)`, id, tenantID, status)
}

// seedDownlinkAttempt queues one command for a new endpoint and records one attempt to hand it over.
func seedDownlinkAttempt(t *testing.T, db *sqlx.DB, name string, eui byte, status string, protected bool) {
	t.Helper()
	endpointID := seedEndpoint(t, db, name, eui, "", "")
	tenantID := tenantOfEndpoint(t, db, endpointID)
	orgID := uuid.New()
	mustExec(t, db, `INSERT INTO organizations (org_id, tenant_id, name) VALUES ($1, $2, $3)`, orgID, tenantID, "org-"+orgID.String())
	queueID := scalar[int64](t, db, `INSERT INTO downlink_queue (ep_eui, tenant_id, organization_id, payload, status, que_id, earliest_at)
		SELECT ep_eui, tenant_id, $2, '\x01', 'pending', $3, NULL FROM endpoints WHERE id = $1 RETURNING id`, endpointID, orgID, 9000+int64(eui))
	counter := "NULL, NULL, NULL"
	if protected {
		counter = "'network', 5, decode(repeat('cd', 32), 'hex')"
	}
	mustExec(t, db, `INSERT INTO downlink_transmissions (tenant_id, downlink_id, attempt, endpoint_id, setup_number, session_number, format,
		crypto_mode, counter_kind, counter, key_fingerprint, payload, status) VALUES ($1, $2, 1, $3, 1, 0, 0, 0, `+counter+`, '\x01', $4)`,
		tenantID, queueID, endpointID, status)
}

// seedUsedNumber marks one packet number used for the endpoint, as settling a reading does.
func seedUsedNumber(t *testing.T, db *sqlx.DB, endpointID int64, number int) {
	t.Helper()
	mustExec(t, db, `INSERT INTO used_packet_counters (tenant_id, endpoint_id, setup_number, session_number, block_index, bitmap)
		VALUES ($1, $2, 1, 0, 0, set_bit(decode(repeat('00', 128), 'hex'), $3, 1))`, tenantOfEndpoint(t, db, endpointID), endpointID, number)
}

// seedOlderNetworkCounter stores the network counter the previous release keeps for the endpoint.
func seedOlderNetworkCounter(t *testing.T, db *sqlx.DB, endpointID int64, counter int) {
	t.Helper()
	seedOlderCounter(t, db, endpointID, "network", counter)
}

// seedOlderCounter stores a packet counter of the given kind the previous release keeps for the endpoint.
func seedOlderCounter(t *testing.T, db *sqlx.DB, endpointID int64, kind string, counter int) {
	t.Helper()
	mustExec(t, db, `INSERT INTO application_packet_counters (endpoint_id, tenant_id, counter_kind, key_check, counter, packet_cnt, rx_time)
		VALUES ($1, $2, $3, decode(repeat('ee', 32), 'hex'), $4, 1, 1)`, endpointID, tenantOfEndpoint(t, db, endpointID), kind, counter)
}

func newTenant(t *testing.T, db *sqlx.DB) int64 {
	t.Helper()
	return scalar[int64](t, db, `INSERT INTO tenants (name) VALUES ($1) RETURNING id`, "tenant-"+uuid.NewString())
}
