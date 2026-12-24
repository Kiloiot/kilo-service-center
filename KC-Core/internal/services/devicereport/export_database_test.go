package devicereport

import (
	"database/sql"
	"strings"
	"testing"

	_ "github.com/lib/pq"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/testsupport"
)

const (
	dbTypeEUI  = "70b3d5670000aaaa"
	dbEvenEUI  = "70b3d56700000001"
	dbBurstEUI = "70b3d56700000002"
	dbQuietEUI = "70b3d56700000003"
	dbOlderEUI = "70b3d56700000004"
)

func exec(t *testing.T, db *sql.DB, query string, args ...any) {
	t.Helper()
	_, err := db.Exec(query, args...)
	require.NoError(t, err)
}

func seedDatabase(t *testing.T, db *sql.DB) {
	t.Helper()
	exec(t, db, `INSERT INTO tenants (id, name) VALUES (7, 'Acme') ON CONFLICT (id) DO NOTHING`)
	exec(t, db, `INSERT INTO manufacturers (id, name, is_system) VALUES ('aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa', 'Maker', true)`)
	exec(t, db, `INSERT INTO device_models (id, manufacturer_id, name, code, is_system) VALUES ('11111111-1111-1111-1111-111111111111', 'aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa', 'Model', 'm1', true)`)
	exec(t, db, `INSERT INTO blueprints (device_model_id, version, spec_json, is_default, is_system, type_eui)
		VALUES ('11111111-1111-1111-1111-111111111111', '1.0.0', $1::jsonb, true, true, decode($2, 'hex'))`,
		`{"version":"1.0.0","typeEui":"`+dbTypeEUI+`","uplink":[{"id":1,"name":"reading","crypto":65,"payload":[{"name":"v","size":8,"type":"uint"}]}]}`, dbTypeEUI)
	for _, eui := range []string{dbEvenEUI, dbBurstEUI, dbQuietEUI, dbOlderEUI} {
		exec(t, db, `INSERT INTO endpoints (tenant_id, owner_tenant_id, ep_eui, name, description, bidi, pre_attach, nwk_key, app_key, device_model_id, type_eui)
			VALUES (7, 7, decode($1, 'hex'), $1, '', true, false, decode('00112233445566778899aabbccddeeff', 'hex'),
			decode('ffeeddccbbaa99887766554433221100', 'hex'), '11111111-1111-1111-1111-111111111111', decode($2, 'hex'))`, eui, dbTypeEUI)
	}
	const minute = int64(60_000_000_000)
	for i := int64(0); i < 60; i++ {
		insertReading(t, db, dbEvenEUI, i*minute, i)
	}
	for i := int64(0); i < 60; i++ {
		insertReading(t, db, dbBurstEUI, (i%5)*1_000_000_000+(i/55)*59*minute, i)
	}
	insertReading(t, db, dbOlderEUI, minute, 1)
	exec(t, db, `UPDATE messages SET duplicate = true WHERE ep_eui = decode($1, 'hex')`, dbOlderEUI)
	exec(t, db, `INSERT INTO basestations (bs_eui, name, tenant_id, is_online) VALUES (decode('aabbccddeeff0011', 'hex'), 'station', 7, false)`)
	exec(t, db, `INSERT INTO downlink_queue (ep_eui, tenant_id, payload, organization_id, status, bs_eui, earliest_at, latest_at)
		VALUES (decode($1, 'hex'), 7, decode('01', 'hex'), gen_random_uuid(), 'queued', decode('aabbccddeeff0011', 'hex'), now(), now() + interval '1 hour')`, dbQuietEUI)
	seedHolds(t, db)
	seedJoins(t, db)
	exec(t, db, `INSERT INTO scaci_sessions (tenant_id, ac_eui, sn_ac_uuid, sn_sc_uuid, status) VALUES (7, decode('0102030405060708', 'hex'),
		decode(repeat('00', 16), 'hex'), decode(repeat('01', 16), 'hex'), 'disconnected')`)
}

func insertReading(t *testing.T, db *sql.DB, eui string, rxNs, packetCnt int64) {
	t.Helper()
	exec(t, db, `INSERT INTO messages (tenant_id, op_id, ep_eui, bs_eui, rx_time, packet_cnt, snr, rssi)
		VALUES (7, 1, decode($1, 'hex'), decode('aabbccddeeff0011', 'hex'), $2, $3, 1, -90)`, eui, rxNs, packetCnt)
}

// TestExportScript_ReadsARealDatabaseIntoTheReport runs the export query on a migrated database with
// synthetic rows and builds the report from the lines it prints.
func TestExportScript_ReadsARealDatabaseIntoTheReport(t *testing.T) {
	dsn, drop := testsupport.NewMigratedDatabase(t)
	t.Cleanup(drop)
	db, err := sql.Open("postgres", dsn)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	seedDatabase(t, db)

	tx, err := db.BeginTx(t.Context(), &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	require.NoError(t, err)
	rows, err := tx.QueryContext(t.Context(), exportQuery)
	require.NoError(t, err)
	var export strings.Builder
	for rows.Next() {
		var line string
		require.NoError(t, rows.Scan(&line))
		export.WriteString(line + "\n")
	}
	require.NoError(t, rows.Err())
	require.NoError(t, rows.Close())
	require.NoError(t, tx.Rollback())

	for _, key := range []string{"00112233445566778899aabbccddeeff", "ffeeddccbbaa99887766554433221100"} {
		assert.NotContains(t, export.String(), key, "a key never leaves the database")
	}
	snapshot, err := ReadExport(strings.NewReader(export.String()))
	require.NoError(t, err)
	report, err := Build(t.Context(), snapshot)
	require.NoError(t, err)

	even, burst := deviceByEUI(t, report, dbEvenEUI), deviceByEUI(t, report, dbBurstEUI)
	assert.Equal(t, PatternEven, even.Traffic.Pattern)
	assert.Equal(t, PatternBurst, burst.Traffic.Pattern)
	assert.EqualValues(t, 60, even.Traffic.Readings)
	assert.Equal(t, DefinitionFound, even.Definition)
	assert.Contains(t, even.Contradicts[0], "permanent network key")
	assert.Len(t, report.Corrections, 4)
	quiet := deviceByEUI(t, report, dbQuietEUI)
	assert.EqualValues(t, 1, quiet.Commands.HeldByStation)
	assert.EqualValues(t, 1, quiet.Commands.AtOfflineStation)
	assert.Equal(t, CounterProvenEmpty, quiet.Counter.State)
	assert.Equal(t, CounterHistoryUnknown, even.Counter.State)
	older := deviceByEUI(t, report, dbOlderEUI)
	assert.Equal(t, CounterHistoryUnknown, older.Counter.State, "a stored copy proves the device was heard")
	assert.Equal(t, PatternOlder, older.Traffic.Pattern)
	require.Len(t, report.Companies, 2)
	assert.True(t, report.Companies[1].Centers[0].Offline)

	acme := report.Companies[1].Holds
	for name, count := range map[string]*int64{"open joins": acme.OpenJoins, "open transmissions": acme.OpenTransmissions,
		"waiting acknowledgments": acme.WaitingAcknowledgments, "station results": acme.UncompletedStationResults,
		"used counters": acme.UsedNetworkCounters, "protected commands": acme.ProtectedCommandsSent, "open attempts": acme.OpenAttempts} {
		require.NotNil(t, count, name)
		assert.EqualValues(t, 1, *count, name)
	}
	assert.Equal(t, 1, report.SilentWithSwitch, "only the attached device without a joined session")
	assert.True(t, hasFinding(deviceByEUI(t, report, dbEvenEUI), codeMissingJoin))
	assert.False(t, hasFinding(deviceByEUI(t, report, dbBurstEUI), codeMissingJoin), "it has a joined session")
	assert.EqualValues(t, 0, *report.Companies[0].Holds.OpenJoins, "a company without any holds counts zero")
}

// seedHolds gives company 7 one of each thing that keeps the older version from stepping back.
func seedHolds(t *testing.T, db *sql.DB) {
	t.Helper()
	endpoint := `(SELECT id FROM endpoints WHERE ep_eui = decode('` + dbBurstEUI + `', 'hex'))`
	exec(t, db, `INSERT INTO pending_joins (tenant_id, endpoint_id, setup_number, attach_cnt, basestation_session_id, operation_id, status, session_key, attach_record, reserved_at)
		VALUES (7, `+endpoint+`, 1, 1, 1, 1, 'reserved', '\x01', '{}', now())`)
	for status, waitingFor := range map[string]any{"open": nil, "settled": "{mqtt}"} {
		exec(t, db, `INSERT INTO uplink_transmissions (reading_id, tenant_id, endpoint_id, ep_eui, setup_number, session_number, packet_cnt, first_arrival_at, decide_at, status, settled_at, ack_channels)
			SELECT gen_random_uuid(), 7, id, ep_eui, 1, 0, 1, now(), now(), $1::varchar, CASE WHEN $1::varchar = 'open' THEN NULL ELSE now() END, $2::message_delivery_channel[] FROM endpoints WHERE id = `+endpoint, status, waitingFor)
	}
	exec(t, db, `INSERT INTO basestation_sessions (basestation_id, tenant_id, sn_bs_uuid, sn_sc_uuid, sn_bs_op_id, sn_sc_op_id, status, remote_addr, can_resume, encoding, started_at)
		SELECT id, 7, decode(repeat('01', 16), 'hex'), decode(repeat('02', 16), 'hex'), 0, 0, 'active', '127.0.0.1', false, 'msgpack', now() FROM basestations`)
	exec(t, db, `INSERT INTO station_operation_results (station_session_id, op_id, tenant_id, reading_id, answered_at)
		SELECT id, 1, 7, gen_random_uuid(), now() FROM basestation_sessions`)
	exec(t, db, `INSERT INTO used_packet_counters (tenant_id, endpoint_id, setup_number, session_number, block_index, bitmap)
		VALUES (7, `+endpoint+`, 1, 0, 0, set_bit(decode(repeat('00', 128), 'hex'), 9, 1))`)
	exec(t, db, `INSERT INTO application_packet_counters (endpoint_id, tenant_id, counter_kind, key_check, counter, packet_cnt, rx_time)
		SELECT id, 7, 'network', decode(repeat('ee', 32), 'hex'), 5, 1, 1 FROM endpoints WHERE id = `+endpoint)
	exec(t, db, `INSERT INTO downlink_transmissions (tenant_id, downlink_id, attempt, endpoint_id, setup_number, session_number, format, crypto_mode,
		counter_kind, counter, key_fingerprint, payload, status)
		SELECT 7, q.id, 1, `+endpoint+`, 1, 0, 0, 0, 'network', 5, decode(repeat('cd', 32), 'hex'), '\x01', 'prepared' FROM downlink_queue q`)
}

// seedJoins attaches two devices; only one of them has a joined session.
func seedJoins(t *testing.T, db *sql.DB) {
	t.Helper()
	exec(t, db, `UPDATE endpoints SET ep_status = 'attached' WHERE ep_eui IN (decode($1, 'hex'), decode($2, 'hex'))`, dbEvenEUI, dbBurstEUI)
	exec(t, db, `INSERT INTO endpoint_sessions (endpoint_id, tenant_id, session_id, attach_cnt, status, started_at, last_activity_at, session_key)
		SELECT id, tenant_id, gen_random_uuid(), 1, 'active', now(), now(), decode(repeat('11', 16), 'hex') FROM endpoints WHERE ep_eui = decode($1, 'hex')`, dbBurstEUI)
}
