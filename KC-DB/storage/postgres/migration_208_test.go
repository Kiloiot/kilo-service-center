package postgres

import (
	"database/sql"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var (
	fingerprintFixture      = make([]byte, 32)
	otherFingerprintFixture = append(make([]byte, 31), 1)
)

// validateCommandProtection: migration 000208 keeps the counters of a key
// beyond the endpoint, binds a source to the endpoint and a transmission to
// its command, and refuses a number used twice.
func validateCommandProtection(t *testing.T, db *sql.DB) {
	var tenantID, endpointID, downlinkID int64
	require.NoError(t, db.QueryRow(`INSERT INTO tenants (name) VALUES ('protection-tenant') RETURNING id`).Scan(&tenantID))
	require.NoError(t, db.QueryRow(`INSERT INTO endpoints (ep_eui, name, tenant_id, owner_tenant_id) VALUES ($1, 'protection-endpoint', $2, $2) RETURNING id`,
		[]byte{0x70, 0xB3, 0xD5, 0x67, 0x70, 0xAA, 0x02, 0x08}, tenantID).Scan(&endpointID))
	require.NoError(t, db.QueryRow(`INSERT INTO downlink_queue (ep_eui, tenant_id, organization_id, payload, status, ac_eui, ac_que_id, earliest_at, latest_at)
		VALUES ($1, $2, gen_random_uuid(), '\x01', 'pending', $3, 1, now(), now() + interval '1 hour') RETURNING id`,
		[]byte{0x70, 0xB3, 0xD5, 0x67, 0x70, 0xAA, 0x02, 0x08}, tenantID, make([]byte, 8)).Scan(&downlinkID))

	var sourceType string
	require.NoError(t, db.QueryRow(`SELECT source_type FROM downlink_queue WHERE id = $1`, downlinkID).Scan(&sourceType))
	assert.Equal(t, "kilocenter", sourceType, "the column defaults to KiloCenter; the migration's own backfill ran before this row existed")
	_, err := db.Exec(`UPDATE downlink_queue SET hold_reason = 'because' WHERE id = $1`, downlinkID)
	assert.Error(t, err, "a hold reason is one of the known ones")
	_, err = db.Exec(`UPDATE downlink_queue SET hold_reason = 'window_not_provable', source_revision = 1 WHERE id = $1`, downlinkID)
	require.NoError(t, err)

	_, err = db.Exec(`INSERT INTO command_sources (endpoint_id, tenant_id, key_fingerprint, source_type, revision)
		VALUES ($1, $2, $3, 'application_center', 1)`, endpointID, tenantID, fingerprintFixture)
	assert.Error(t, err, "an application center source names the center")
	_, err = db.Exec(`INSERT INTO command_sources (endpoint_id, tenant_id, key_fingerprint, source_type, revision)
		VALUES ($1, $2, $3, 'kilocenter', 1)`, endpointID, tenantID, fingerprintFixture)
	require.NoError(t, err)
	_, err = db.Exec(`INSERT INTO command_sources (endpoint_id, tenant_id, key_fingerprint, source_type, revision)
		VALUES ($1, $2, $3, 'kilocenter', 1)`, endpointID, tenantID, fingerprintFixture)
	assert.Error(t, err, "one source per endpoint and key")

	_, err = db.Exec(`INSERT INTO application_key_counters (key_fingerprint, direction, last_number) VALUES ($1, 'downlink', 4294967296)`, fingerprintFixture)
	assert.Error(t, err, "a counter never exceeds 32 bits")
	_, err = db.Exec(`INSERT INTO application_key_counters (key_fingerprint, direction, last_number) VALUES ($1, 'downlink', 7)`, fingerprintFixture)
	require.NoError(t, err)

	const attempt = `INSERT INTO downlink_transmissions
		(tenant_id, downlink_id, attempt, endpoint_id, setup_number, session_number, format, crypto_mode, key_fingerprint, counter_kind, counter, payload)
		VALUES ($1, $2, $3, $4, 1, 0, 0, 65, $5, $6, $7, '\x0102')`
	_, err = db.Exec(attempt, tenantID, downlinkID, 1, endpointID, fingerprintFixture, "application", 8)
	require.NoError(t, err)
	_, err = db.Exec(attempt, tenantID, downlinkID, 1, endpointID, otherFingerprintFixture, "application", 9)
	assert.Error(t, err, "one row per attempt")
	_, err = db.Exec(attempt, tenantID, downlinkID, 2, endpointID, fingerprintFixture, "application", 8)
	assert.Error(t, err, "a number under one key is used once")
	_, err = db.Exec(attempt, tenantID, downlinkID, 3, endpointID, otherFingerprintFixture, "application", 8)
	require.NoError(t, err, "the same number under another key is another telegram")
	_, err = db.Exec(attempt, tenantID, downlinkID, 4, endpointID, fingerprintFixture, "network", 8)
	require.NoError(t, err)
	_, err = db.Exec(attempt, tenantID, downlinkID, 5, endpointID, otherFingerprintFixture, "network", 8)
	assert.Error(t, err, "a radio counter is used once in a session of one setup")
	_, err = db.Exec(`INSERT INTO downlink_transmissions
		(tenant_id, downlink_id, attempt, endpoint_id, setup_number, session_number, format, crypto_mode, counter, payload)
		VALUES ($1, $2, 6, $3, 1, 0, 0, 65, 3, '\x01')`, tenantID, downlinkID, endpointID)
	assert.Error(t, err, "a number needs its kind and key")
	_, err = db.Exec(`INSERT INTO downlink_transmissions
		(tenant_id, downlink_id, attempt, endpoint_id, setup_number, session_number, format, crypto_mode, payload)
		VALUES ($1, $2, 7, $3, 1, 0, 0, 0, '\x01')`, tenantID, downlinkID, endpointID)
	require.NoError(t, err, "unprotected data takes no number")

	_, err = db.Exec(`DELETE FROM endpoints WHERE id = $1`, endpointID)
	require.NoError(t, err)
	var sources, attempts, counters int
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM command_sources WHERE endpoint_id = $1`, endpointID).Scan(&sources))
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM downlink_transmissions WHERE downlink_id = $1`, downlinkID).Scan(&attempts))
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM application_key_counters WHERE key_fingerprint = $1`, fingerprintFixture).Scan(&counters))
	assert.Zero(t, sources, "the source goes with the endpoint")
	assert.Zero(t, attempts, "the attempts go with the endpoint")
	assert.Equal(t, 1, counters, "the counter survives the endpoint")
	_, err = db.Exec(`DELETE FROM application_key_counters`)
	require.NoError(t, err, "the step back refuses while a number was used, so the check leaves none")
	_, err = db.Exec(`DELETE FROM downlink_queue WHERE id = $1`, downlinkID)
	require.NoError(t, err, "older step backs refuse rows the check made")
}

func TestMigration208BackfillsTheSourceOfApplicationCenterCommands(t *testing.T) {
	h := newMigrationHarness(t)
	h.migrateTo(202)
	tenantA, _ := h.seedTenantAndBaseStation("70b3d59cd0000208")
	h.seedDownlinkRow(tenantA, 4201, "pending")
	h.exec(`UPDATE downlink_queue SET ac_eui = $1, ac_que_id = 1 WHERE que_id = 4201`, make([]byte, 8))
	h.seedDownlinkRow(tenantA, 4202, "pending")

	h.migrateTo(208)

	var fromCenter, fromKiloCenter string
	require.NoError(t, h.db.QueryRow(`SELECT source_type FROM downlink_queue WHERE que_id = 4201`).Scan(&fromCenter))
	require.NoError(t, h.db.QueryRow(`SELECT source_type FROM downlink_queue WHERE que_id = 4202`).Scan(&fromKiloCenter))
	assert.Equal(t, "application_center", fromCenter)
	assert.Equal(t, "kilocenter", fromKiloCenter)
}

func TestMigration208StepBackRefusesAfterANumberWasUsed(t *testing.T) {
	h := newMigrationHarness(t)
	h.migrateTo(208)

	h.exec(`INSERT INTO application_key_counters (key_fingerprint, direction, last_number) VALUES ($1, 'downlink', 0)`, fingerprintFixture)
	err := h.m.Migrate(202)
	assert.ErrorContains(t, err, "cannot step back")
	require.NoError(t, h.m.Force(208))
	assert.True(t, h.tableExists("application_key_counters"), "nothing changed")

	h.exec(`DELETE FROM application_key_counters`)
	require.NoError(t, h.m.Migrate(202))
	assert.False(t, h.tableExists("downlink_transmissions"))
	assert.False(t, h.columnExists("downlink_queue", "hold_reason"))
}
