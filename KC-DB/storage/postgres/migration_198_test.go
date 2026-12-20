package postgres

import (
	"database/sql"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const migrationEventListOrderIndex uint = 198

const eventListOrderIndexName = "idx_system_events_tenant_order"

// eventListOrderIndex reads the index's validity and its columns with their
// directions, or reports it missing.
func eventListOrderIndex(t *testing.T, h *migrationHarness) (valid bool, columns []string, exists bool) {
	t.Helper()
	err := h.db.QueryRow(`SELECT i.indisvalid
		FROM pg_index i JOIN pg_class c ON c.oid = i.indexrelid
		WHERE c.relname = $1`, eventListOrderIndexName).Scan(&valid)
	if err != nil {
		return false, nil, false
	}
	rows, err := h.db.Query(`SELECT a.attname || CASE WHEN (i.indoption[k.n - 1] & 1) = 1 THEN ' DESC' ELSE ' ASC' END
		FROM pg_index i
		JOIN pg_class c ON c.oid = i.indexrelid
		CROSS JOIN LATERAL generate_series(1, i.indnkeyatts) AS k(n)
		JOIN pg_attribute a ON a.attrelid = i.indrelid AND a.attnum = i.indkey[k.n - 1]
		WHERE c.relname = $1 ORDER BY k.n`, eventListOrderIndexName)
	require.NoError(t, err)
	defer func() { require.NoError(t, rows.Close()) }()
	for rows.Next() {
		var column string
		require.NoError(t, rows.Scan(&column))
		columns = append(columns, column)
	}
	require.NoError(t, rows.Err())
	return valid, columns, true
}

// The migration builds the event list's order index, and stepping down drops it.
func TestMigration198BuildsTheEventListOrderIndex(t *testing.T) {
	h := newMigrationHarness(t)
	h.migrateTo(migrationEventListOrderIndex - 1)
	_, _, exists := eventListOrderIndex(t, h)
	assert.False(t, exists)

	h.migrateTo(migrationEventListOrderIndex)
	valid, columns, exists := eventListOrderIndex(t, h)
	require.True(t, exists)
	assert.True(t, valid)
	assert.Equal(t, []string{"tenant_id ASC", "occurred_at DESC", "recorded_at DESC", "id DESC"}, columns)

	h.stepDown()
	_, _, exists = eventListOrderIndex(t, h)
	assert.False(t, exists)
}

// validateEventListOrderIndex: after migration 000198 the order index exists and is valid.
func validateEventListOrderIndex(t *testing.T, db *sql.DB) {
	var valid bool
	require.NoError(t, db.QueryRow(`SELECT i.indisvalid FROM pg_index i
		JOIN pg_class c ON c.oid = i.indexrelid WHERE c.relname = $1`, eventListOrderIndexName).Scan(&valid))
	assert.True(t, valid)
}
