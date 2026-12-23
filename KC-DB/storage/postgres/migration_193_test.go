package postgres

import (
	"database/sql"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const migrationAPIKeysFollowOwner uint = 193

func (h *migrationHarness) seedPersonalAPIKey(tenantID int64, orgID, userID uuid.UUID) {
	h.t.Helper()
	h.exec(`INSERT INTO identity.api_keys (id, tenant_id, org_id, user_id, name, key_hash, key_prefix, key_type, is_active)
	        VALUES ($1, $2, $3, $4, 'personal', $5, 'kc_m193', 'user', true)`,
		uuid.New(), tenantID, orgID, userID, uuid.NewString())
}

// validateAPIKeysFollowOwnerDeletion: migration 000193 deletes a personal API
// key with its owner.
func validateAPIKeysFollowOwnerDeletion(t *testing.T, db *sql.DB) {
	var onDelete string
	require.NoError(t, db.QueryRow(`SELECT confdeltype FROM pg_constraint
		WHERE conname = 'api_keys_user_id_fkey' AND conrelid = 'identity.api_keys'::regclass`).Scan(&onDelete))
	assert.Equal(t, "c", onDelete, "ON DELETE CASCADE")
}

// TestMigration193DeletesPersonalKeysWithTheirOwner: before the migration a
// personal key blocks deleting its owner; after it the key goes with the
// owner, and the downgrade restores the blocking key.
func TestMigration193DeletesPersonalKeysWithTheirOwner(t *testing.T) {
	h := newMigrationHarness(t)
	h.migrateTo(migrationAPIKeysFollowOwner - 1)
	tenantID, _ := h.seedTenantAndBaseStation("70b3d59cd0000193")
	orgID := uuid.New()
	h.exec(`INSERT INTO identity.organizations (org_id, tenant_id, name) VALUES ($1, $2, 'key owners')`, orgID, tenantID)

	blocked := h.seedUser("blocked@example.com", userSwitches{})
	h.seedPersonalAPIKey(tenantID, orgID, blocked)
	_, err := h.db.Exec(`DELETE FROM identity.users WHERE id = $1`, blocked)
	require.Error(t, err, "a personal key blocks deleting its owner before the migration")

	h.migrateTo(migrationAPIKeysFollowOwner)
	h.exec(`DELETE FROM identity.users WHERE id = $1`, blocked)
	assert.Equal(t, int64(0), h.queryInt(`SELECT count(*) FROM identity.api_keys WHERE user_id = $1`, blocked),
		"deleting the owner deletes the personal key")

	kept := h.seedUser("kept@example.com", userSwitches{})
	h.seedPersonalAPIKey(tenantID, orgID, kept)
	h.stepDown()
	_, err = h.db.Exec(`DELETE FROM identity.users WHERE id = $1`, kept)
	require.Error(t, err, "the downgrade restores the blocking key")
	h.migrateTo(migrationAPIKeysFollowOwner)
}
