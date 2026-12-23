package postgres

import (
	"database/sql"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

const migrationNetworkWideSessions uint = 196

// validateBaseStationSessionNetworkWide: migration 000196 marks the sessions
// begun while every station is sent every tenant's attachments, off by default.
func validateBaseStationSessionNetworkWide(t *testing.T, db *sql.DB) {
	var dataType, nullable string
	var def sql.NullString
	require.NoError(t, db.QueryRow(`SELECT data_type, is_nullable, column_default FROM information_schema.columns
		WHERE table_name = 'basestation_sessions' AND column_name = 'is_network_wide'`).Scan(&dataType, &nullable, &def))
	assert.Equal(t, "boolean", dataType)
	assert.Equal(t, "NO", nullable)
	assert.Equal(t, "false", def.String)
}

// insertPreviousReleaseSession writes a session row the way a process of the
// previous release does, which knows nothing of is_network_wide.
func (h *migrationHarness) insertPreviousReleaseSession(tenantID, basestationID int64, status models.BaseStationSessionStatus, snBsUUID uuid.UUID) int64 {
	h.t.Helper()
	var id int64
	require.NoError(h.t, h.db.QueryRow(
		`INSERT INTO basestation_sessions (basestation_id, tenant_id, sn_bs_uuid, status, can_resume)
		 VALUES ($1, $2, $3, $4, true) RETURNING id`,
		basestationID, tenantID, snBsUUID[:], string(status)).Scan(&id))
	return id
}

// Migration 000196 leaves out of the network-wide sessions every row written
// before it and every row a previous release's process writes during the
// upgrade; which of them resume is pinned with migration 000200.
func TestMigration196MarksPreviousReleaseSessionsNotNetworkWide(t *testing.T) {
	h := newMigrationHarness(t)
	h.migrateTo(migrationNetworkWideSessions - 1)
	tenantID, basestationID := h.seedTenantAndBaseStation("70b3d59cd0000196")
	before := h.insertPreviousReleaseSession(tenantID, basestationID, models.SessionStatusDisconnected, uuid.New())

	h.migrateTo(migrationNetworkWideSessions)
	during := h.insertPreviousReleaseSession(tenantID, basestationID, models.SessionStatusActive, uuid.New())

	assert.Zero(t, h.queryInt(`SELECT count(*) FROM basestation_sessions WHERE id IN ($1, $2) AND is_network_wide`, before, during))

	h.stepDown()
	assert.False(t, h.columnExists("basestation_sessions", "is_network_wide"))
}
