package postgres

import (
	"database/sql"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const migrationNetworkApproval uint = 199

// validateBaseStationNetworkApproval: migration 000199 adds the approval for
// the shared network, withheld from every station by default.
func validateBaseStationNetworkApproval(t *testing.T, db *sql.DB) {
	var dataType, nullable string
	var def sql.NullString
	require.NoError(t, db.QueryRow(`SELECT data_type, is_nullable, column_default FROM information_schema.columns
		WHERE table_name = 'basestations' AND column_name = 'is_network_approved'`).Scan(&dataType, &nullable, &def))
	assert.Equal(t, "boolean", dataType)
	assert.Equal(t, "NO", nullable)
	assert.Equal(t, "false", def.String)
}

// Migration 000199 starts every existing station not approved, and its down
// removes the approval.
func TestMigration199StartsEveryStationNotApproved(t *testing.T) {
	h := newMigrationHarness(t)
	h.migrateTo(migrationNetworkWideSessions)
	_, basestationID := h.seedTenantAndBaseStation("70b3d59cd0000199")

	h.migrateTo(migrationNetworkApproval)
	assert.Zero(t, h.queryInt(`SELECT count(*) FROM basestations WHERE id = $1 AND is_network_approved`, basestationID))

	h.stepDown()
	assert.False(t, h.columnExists("basestations", "is_network_approved"))
}
