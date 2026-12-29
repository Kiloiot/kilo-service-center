package postgres

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Kiloiot/kilo-service-center/pkg/clock"
	"github.com/Kiloiot/kilo-service-center/pkg/logger"
	"github.com/Kiloiot/kilo-service-center/pkg/testutil"
)

const (
	exactTextWithZeroByte = `{"a":"x\u0000y"}`
	exactTextLiteral      = `{"a":"x\\u0000y"}`
)

// A reading's exact text keeps a zero byte as the escape the device sent and
// a literal backslash-u-0000 as its own text, through archive, restore and purge.
func TestArchival_ExactTextWithAZeroByteStaysApartFromTheLiteralText(t *testing.T) {
	sqlxDB, cleanup := SetupPostgresContainer(t)
	defer cleanup()
	createTestTenant(t, sqlxDB, 101, "ExactTextTenant")
	ctx := testutil.TestContext()
	service := NewArchivalService(sqlxDB.DB, logger.Get(), clock.SystemClock{})
	old := time.Now().Add(-100 * 24 * time.Hour)
	zero := insertArchivalMessage(t, sqlxDB, archivalMessageParams{TenantID: 101, EpEUI: 0xCAFE01, BsEUI: 0x70B3D59CD00009E6, ReceivedAt: old})
	literal := insertArchivalMessage(t, sqlxDB, archivalMessageParams{TenantID: 101, EpEUI: 0xCAFE02, BsEUI: 0x70B3D59CD00009E6, ReceivedAt: old.Add(time.Hour)})
	for id, text := range map[string]string{zero: exactTextWithZeroByte, literal: exactTextLiteral} {
		_, err := sqlxDB.Exec(`UPDATE messages SET decoded_payload_exact = $1 WHERE id = $2`, text, id)
		require.NoError(t, err)
	}
	exactIn := func(table, id string) string {
		var text string
		require.NoError(t, sqlxDB.QueryRow(`SELECT decoded_payload_exact FROM `+table+` WHERE id = $1`, id).Scan(&text))
		return text
	}

	archived, err := service.ArchiveOldMessages(ctx, 90*24*time.Hour)
	require.NoError(t, err)
	require.EqualValues(t, 2, archived)
	assert.Equal(t, exactTextWithZeroByte, exactIn("messages_archive", zero))
	assert.Equal(t, exactTextLiteral, exactIn("messages_archive", literal))

	purged, err := service.PurgeArchivedMessages(ctx, time.Now().Add(time.Hour))
	require.NoError(t, err)
	require.EqualValues(t, 2, purged, "the purge removes the archived rows from the main table")
	assert.Equal(t, exactTextWithZeroByte, exactIn("messages_archive", zero), "and leaves the archive whole")

	_, err = sqlxDB.Exec(`INSERT INTO messages (` + archivedMessageColumns + `) SELECT ` + archivedMessageColumns + ` FROM messages_archive`)
	require.NoError(t, err)
	assert.Equal(t, exactTextWithZeroByte, exactIn("messages", zero), "a restored reading keeps its zero byte")
	assert.Equal(t, exactTextLiteral, exactIn("messages", literal), "and the literal text stays literal")
}
