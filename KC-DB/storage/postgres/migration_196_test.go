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

// A station whose session began while it was sent only its own tenant's
// attachments must start a new session, whichever process wrote the row and
// whenever: a resumed session is never sent the attachments it missed.
func TestMigration196ResumesOnlySessionsBegunNetworkWide(t *testing.T) {
	h := newMigrationHarness(t)
	h.migrateTo(migrationNetworkWideSessions - 1)
	ctx := testutil.TestContext()
	repo := NewBaseStationSessionRepository(sqlx.NewDb(h.db, "postgres"), clock.SystemClock{}, logger.Get())

	tenantID, basestationID := h.seedTenantAndBaseStation("70b3d59cd0000196")
	bsEUI := []byte{0x70, 0xb3, 0xd5, 0x9c, 0xd0, 0x00, 0x01, 0x96}
	scEUI := models.EUI{0x70, 0xb3, 0xd5, 0x9c, 0xd0, 0x00, 0x0f, 0x96}
	claim := "conn-claim"
	claimReq := &models.BaseStationSessionUpdateRequest{ConnectionId: &claim}

	before := uuid.New()
	h.insertPreviousReleaseSession(tenantID, basestationID, models.SessionStatusDisconnected, before)

	h.migrateTo(migrationNetworkWideSessions)

	_, err := repo.FindResumableSession(ctx, tenantID, bsEUI, before)
	require.ErrorIs(t, err, storage.ErrNotFound, "a session from before the upgrade is not resumed")
	info, err := repo.CheckSessionResumable(ctx, tenantID, before, 0)
	require.NoError(t, err)
	assert.False(t, info.CanResume, "nor reported as resumable")
	resumable := true
	listed, _, err := repo.ListSessions(ctx, &models.BaseStationSessionFilter{TenantID: tenantID, CanResume: &resumable})
	require.NoError(t, err)
	assert.Empty(t, listed, "nor listed as resumable")

	duringUpgrade := uuid.New()
	adoptedID := h.insertPreviousReleaseSession(tenantID, basestationID, models.SessionStatusActive, duringUpgrade)
	adopted, err := repo.DisconnectAbandonedSessions(ctx, scEUI)
	require.NoError(t, err)
	require.Contains(t, adopted, adoptedID)
	_, err = repo.FindResumableSession(ctx, tenantID, bsEUI, duringUpgrade)
	require.ErrorIs(t, err, storage.ErrNotFound,
		"a session the previous release began after the migration ran is not resumed either")
	claimed, err := repo.ActivateSessionIfResumable(ctx, tenantID, adoptedID, claimReq)
	require.NoError(t, err)
	assert.False(t, claimed, "nor can a connect claim it")

	after := uuid.New()
	connID := "conn-196"
	created, err := repo.CreateSession(ctx, &models.BaseStationSessionCreateRequest{
		BaseStationID: basestationID,
		TenantID:      tenantID,
		SnBsUuid:      after,
		SnScUuid:      uuid.New(),
		ConnectionId:  &connID,
		CanResume:     true,
		ScEui:         scEUI,
	})
	require.NoError(t, err)
	require.NoError(t, repo.MarkDisconnected(ctx, tenantID, created.ID, connID))
	resumed, err := repo.FindResumableSession(ctx, tenantID, bsEUI, after)
	require.NoError(t, err, "a session this release began resumes")
	assert.Equal(t, created.ID, resumed.ID)
	claimed, err = repo.ActivateSessionIfResumable(ctx, tenantID, created.ID, claimReq)
	require.NoError(t, err)
	assert.True(t, claimed)

	h.stepDown()
	assert.False(t, h.columnExists("basestation_sessions", "is_network_wide"))
}
