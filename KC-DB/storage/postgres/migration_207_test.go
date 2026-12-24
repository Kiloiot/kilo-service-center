package postgres

import (
	"database/sql"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const migrationLatestReadingIndex uint = 207

const latestReadingIndexName = "idx_messages_endpoint_received"

func latestReadingIndexValid(h *migrationHarness) (valid, exists bool) {
	err := h.db.QueryRow(`SELECT i.indisvalid FROM pg_index i
		JOIN pg_class c ON c.oid = i.indexrelid WHERE c.relname = $1`, latestReadingIndexName).Scan(&valid)
	return valid, err == nil
}

// The migration builds the newest-reading index, and stepping down drops it.
func TestMigration207BuildsTheLatestReadingIndex(t *testing.T) {
	h := newMigrationHarness(t)
	h.migrateTo(205)
	_, exists := latestReadingIndexValid(h)
	assert.False(t, exists)

	h.migrateTo(migrationLatestReadingIndex)
	valid, exists := latestReadingIndexValid(h)
	require.True(t, exists)
	assert.True(t, valid)

	h.stepDown()
	_, exists = latestReadingIndexValid(h)
	assert.False(t, exists)
}

// validateLatestReadingIndex: after migration 000207 the newest-reading index exists and is valid.
func validateLatestReadingIndex(t *testing.T, db *sql.DB) {
	var valid bool
	require.NoError(t, db.QueryRow(`SELECT i.indisvalid FROM pg_index i
		JOIN pg_class c ON c.oid = i.indexrelid WHERE c.relname = $1`, latestReadingIndexName).Scan(&valid))
	assert.True(t, valid)
}
