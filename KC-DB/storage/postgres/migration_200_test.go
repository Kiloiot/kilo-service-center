package postgres

import (
	"database/sql"
	"testing"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Kiloiot/kilo-service-center/KC-DB/storage"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
	"github.com/Kiloiot/kilo-service-center/pkg/clock"
	"github.com/Kiloiot/kilo-service-center/pkg/logger"
	"github.com/Kiloiot/kilo-service-center/pkg/testutil"
)

const (
	migrationNetworkApprovalDropped uint = 200
	migrationStationAttachments     uint = 206
	networkWideSessionComment            = "Session begun while every base station is sent every tenant's attachments; only such a session is resumed"
)

// validateBaseStationNetworkApprovalDropped: migration 000200 removes the
// approval, and a session is network-wide again by the rule of 000196.
func validateBaseStationNetworkApprovalDropped(t *testing.T, db *sql.DB) {
	var approval int
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM information_schema.columns
		WHERE table_name = 'basestations' AND column_name = 'is_network_approved'`).Scan(&approval))
	assert.Zero(t, approval)
	var comment sql.NullString
	require.NoError(t, db.QueryRow(`SELECT col_description('basestation_sessions'::regclass, attnum)
		FROM pg_attribute WHERE attrelid = 'basestation_sessions'::regclass AND attname = 'is_network_wide'`).Scan(&comment))
	assert.Equal(t, networkWideSessionComment, comment.String)
}

// insertSession writes a disconnected resumable session row, network-wide or not.
func (h *migrationHarness) insertSession(tenantID, basestationID int64, networkWide bool) uuid.UUID {
	h.t.Helper()
	snBsUUID := uuid.New()
	h.exec(`INSERT INTO basestation_sessions (basestation_id, tenant_id, sn_bs_uuid, status, can_resume, is_network_wide)
		VALUES ($1, $2, $3, $4, true, $5)`,
		basestationID, tenantID, snBsUUID[:], string(models.SessionStatusDisconnected), networkWide)
	return snBsUUID
}

// sessionResume reads, through every resume query, whether one session row resumes.
type sessionResume struct {
	t        *testing.T
	repo     *BaseStationSessionRepository
	tenantID int64
	bsEUI    []byte
}

func (r sessionResume) resumes(snBsUUID uuid.UUID) bool {
	r.t.Helper()
	found, err := r.repo.FindResumableSession(testutil.TestContext(), r.tenantID, r.bsEUI, snBsUUID)
	if err != nil {
		require.ErrorIs(r.t, err, storage.ErrNotFound)
	}
	return found != nil
}

func (r sessionResume) listedResumable() int {
	r.t.Helper()
	resumable := true
	_, listed, err := r.repo.ListSessions(testutil.TestContext(), &models.BaseStationSessionFilter{TenantID: r.tenantID, CanResume: &resumable})
	require.NoError(r.t, err)
	stats, err := r.repo.GetSessionStatistics(testutil.TestContext(), r.tenantID)
	require.NoError(r.t, err)
	assert.EqualValues(r.t, listed, stats.ResumableSessions, "the statistics count the listed sessions")
	return int(listed)
}

// After migration 000200 every station, approved before or not, resumes only
// a network-wide session, every new session is network-wide, and the down
// brings the approval back, off for every station.
func TestMigration200ResumesOnlyNetworkWideSessions(t *testing.T) {
	h := newMigrationHarness(t)
	h.migrateTo(migrationNetworkApproval)
	ctx := testutil.TestContext()
	sessions := NewBaseStationSessionRepository(sqlx.NewDb(h.db, "postgres"), clock.SystemClock{}, logger.Get())

	tenantID, basestationID := h.seedTenantAndBaseStation("70b3d59cd0000200")
	bsEUI := []byte{0x70, 0xb3, 0xd5, 0x9c, 0xd0, 0x00, 0x02, 0x00}
	h.exec(`UPDATE basestations SET is_network_approved = true WHERE id = $1`, basestationID)
	networkWide := h.insertSession(tenantID, basestationID, true)
	ownTenant := h.insertSession(tenantID, basestationID, false)

	h.migrateTo(migrationNetworkApprovalDropped)
	resume := sessionResume{t: t, repo: sessions, tenantID: tenantID, bsEUI: bsEUI}

	assert.True(t, resume.resumes(networkWide), "a network-wide session resumes")
	assert.False(t, resume.resumes(ownTenant), "a session begun with only its own tenant's attachments starts over")
	assert.Equal(t, 1, resume.listedResumable())
	claim := "conn-claim"
	ownTenantID := h.queryInt(`SELECT id FROM basestation_sessions WHERE sn_bs_uuid = $1`, ownTenant[:])
	claimed, err := sessions.ActivateSessionIfResumable(ctx, tenantID, ownTenantID, &models.BaseStationSessionUpdateRequest{ConnectionId: &claim})
	require.NoError(t, err)
	assert.False(t, claimed, "nor can a connect claim it")

	// This release writes a column a later version adds.
	h.exec(`ALTER TABLE basestation_sessions ADD COLUMN synchronized_at TIMESTAMPTZ`)
	h.migrateTo(migrationStationAttachments)
	connID := "conn-200"
	created, err := sessions.CreateSession(ctx, &models.BaseStationSessionCreateRequest{
		BaseStationID: basestationID, TenantID: tenantID, SnBsUuid: uuid.New(), SnScUuid: uuid.New(),
		ConnectionId: &connID, CanResume: true,
		ScEui: models.EUI{0x70, 0xb3, 0xd5, 0x9c, 0xd0, 0x00, 0x0f, 0x20},
	})
	require.NoError(t, err)
	require.NoError(t, sessions.MarkDisconnected(ctx, tenantID, created.ID, connID))
	assert.True(t, resume.resumes(created.SnBsUuid), "a new session is network-wide and resumes")
	assert.Equal(t, 2, resume.listedResumable())

	h.migrateTo(migrationNetworkApprovalDropped)
	h.stepDown()
	assert.True(t, h.columnExists("basestations", "is_network_approved"))
	assert.Zero(t, h.queryInt(`SELECT count(*) FROM basestations WHERE id = $1 AND is_network_approved`, basestationID))
	assert.Equal(t, "Session begun while its base station was approved for the shared network; resumed only while the approval still matches",
		h.columnComment("basestation_sessions", "is_network_wide"))
}
