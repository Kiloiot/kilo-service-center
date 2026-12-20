package postgres

import (
	"database/sql"
	"regexp"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const migrationCurrentBSSCIComments uint = 197

// recitedComments are the tables and columns whose comment migration 000197 rewrites.
var recitedComments = []string{
	"basestation_sessions",
	"basestation_sessions.encoding",
	"basestations.bs_config",
	"basestations.cpu_load",
	"basestations.duty_cycle",
	"basestations.memory_load",
	"basestations.system_time",
	"basestations.temperature_celsius",
	"basestations.uptime_seconds",
	"dl_rx_status_queries.bs_op_id_actual",
	"dl_rx_status_queries.op_id",
	"downlink_queue.endpoint_acked_at",
	"downlink_queue.priority",
	"downlink_queue.tx_bs_eui",
	"downlink_queue.user_data",
	"endpoints.dual_chan",
	"endpoints.last_detach_packet_cnt",
	"endpoints.long_blk_dist",
	"endpoints.profile_changed_at",
	"endpoints.wide_carr_off",
	"mioty_message_deduplication.first_rx_time",
}

// supersededBSSCISection matches a BSSCI citation in the numbering of the
// original edition, which the current one replaced.
var supersededBSSCISection = regexp.MustCompile(`BSSCI (v1\.0\.0 )?(§|Section )?(3\.\d|2\.5)`)

// storedComments are the comments of the public tables and their columns, keyed
// by table or table.column.
func storedComments(t *testing.T, db *sql.DB) map[string]string {
	t.Helper()
	rows, err := db.Query(`SELECT c.relname || COALESCE('.' || a.attname, ''), d.description
		FROM pg_description d
		JOIN pg_class c ON c.oid = d.objoid AND d.classoid = 'pg_class'::regclass
		JOIN pg_namespace n ON n.oid = c.relnamespace AND n.nspname = 'public'
		LEFT JOIN pg_attribute a ON a.attrelid = c.oid AND a.attnum = d.objsubid AND d.objsubid > 0`)
	require.NoError(t, err)
	defer func() { require.NoError(t, rows.Close()) }()
	comments := make(map[string]string)
	for rows.Next() {
		var object, comment string
		require.NoError(t, rows.Scan(&object, &comment))
		comments[object] = comment
	}
	require.NoError(t, rows.Err())
	return comments
}

// validateCurrentBSSCIComments: after migration 000197 no stored comment cites
// the superseded BSSCI numbering.
func validateCurrentBSSCIComments(t *testing.T, db *sql.DB) {
	for object, comment := range storedComments(t, db) {
		assert.NotRegexp(t, supersededBSSCISection, comment, object)
	}
}

// The migration rewrites exactly its own comments, and stepping down restores
// the previous ones.
func TestMigration197RewritesOnlyItsComments(t *testing.T) {
	h := newMigrationHarness(t)
	h.migrateTo(migrationCurrentBSSCIComments - 1)
	before := storedComments(t, h.db)

	h.migrateTo(migrationCurrentBSSCIComments)
	after := storedComments(t, h.db)
	var changed []string
	for object, comment := range after {
		if before[object] != comment {
			changed = append(changed, object)
		}
	}
	assert.ElementsMatch(t, recitedComments, changed)
	assert.Len(t, after, len(before))
	validateCurrentBSSCIComments(t, h.db)

	h.stepDown()
	assert.Equal(t, before, storedComments(t, h.db))

	h.migrateTo(migrationCurrentBSSCIComments)
	assert.Equal(t, after, storedComments(t, h.db))
}
