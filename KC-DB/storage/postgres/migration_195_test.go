package postgres

import (
	"database/sql"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// validateEndpointAttachmentPaging: migration 000195 indexes the endpoints by
// ep_status and id, and names last_attached_bs_eui the station that last
// heard the endpoint.
func validateEndpointAttachmentPaging(t *testing.T, db *sql.DB) {
	var index string
	require.NoError(t, db.QueryRow(`SELECT indexdef FROM pg_indexes
		WHERE indexname = 'idx_endpoints_ep_status_id'`).Scan(&index))
	assert.Contains(t, index, "(ep_status, id)")
	var comment string
	require.NoError(t, db.QueryRow(`SELECT col_description('endpoints'::regclass, attnum) FROM pg_attribute
		WHERE attrelid = 'endpoints'::regclass AND attname = 'last_attached_bs_eui'`).Scan(&comment))
	assert.Contains(t, comment, "last heard the endpoint")
}
