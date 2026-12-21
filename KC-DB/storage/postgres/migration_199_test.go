package postgres

import (
	"database/sql"
	"testing"
	"time"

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

// insertSession writes a disconnected resumable session row begun approved
// for the shared network or not.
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
	ctx := testutil.TestContext()
	found, err := r.repo.FindResumableSession(ctx, r.tenantID, r.bsEUI, snBsUUID)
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

// A station starts not approved, only a session begun under its current
// approval resumes, and changing the approval stops every session begun
// under the other one from resuming.
func TestMigration199ResumesOnlySessionsBegunUnderTheCurrentApproval(t *testing.T) {
	h := newMigrationHarness(t)
	h.migrateTo(migrationNetworkWideSessions)
	ctx := testutil.TestContext()
	db := sqlx.NewDb(h.db, "postgres")
	sessions := NewBaseStationSessionRepository(db, clock.SystemClock{}, logger.Get())
	stations := NewBaseStationRepository(db, clock.SystemClock{}, logger.Get())

	tenantID, basestationID := h.seedTenantAndBaseStation("70b3d59cd0000199")
	bsEUI := []byte{0x70, 0xb3, 0xd5, 0x9c, 0xd0, 0x00, 0x01, 0x99}
	networkWide := h.insertSession(tenantID, basestationID, true)
	ownTenant := h.insertSession(tenantID, basestationID, false)

	h.migrateTo(migrationNetworkApproval)
	resume := sessionResume{t: t, repo: sessions, tenantID: tenantID, bsEUI: bsEUI}

	station, err := stations.GetByEUIGlobal(ctx, bsEUI)
	require.NoError(t, err)
	assert.False(t, station.IsNetworkApproved, "an existing station starts not approved")
	assert.False(t, resume.resumes(networkWide), "a session begun network-wide does not continue unapproved")
	assert.True(t, resume.resumes(ownTenant), "a session begun with only its own tenant's attachments continues")
	assert.Equal(t, 1, resume.listedResumable())

	_, _, err = stations.SetNetworkApproval(ctx, bsEUI, true)
	require.ErrorIs(t, err, storage.ErrStationCertificateMissing, "a station without a pinned certificate is not approved")
	pinned, err := stations.UpdateTLSFingerprintIfBlank(ctx, tenantID, basestationID, "fingerprint-199")
	require.NoError(t, err)
	require.True(t, pinned)

	approved, changed, err := stations.SetNetworkApproval(ctx, bsEUI, true)
	require.NoError(t, err)
	assert.True(t, changed)
	assert.True(t, approved.IsNetworkApproved)
	assert.Equal(t, basestationID, approved.ID)
	again, changed, err := stations.SetNetworkApproval(ctx, bsEUI, true)
	require.NoError(t, err)
	assert.False(t, changed, "approving an approved station changes nothing")
	assert.True(t, again.IsNetworkApproved)
	assert.True(t, resume.resumes(networkWide))
	assert.False(t, resume.resumes(ownTenant), "an approved station starts a new session to receive every tenant's attachments")
	assert.Equal(t, 1, resume.listedResumable())

	connID := "conn-199"
	created, err := sessions.CreateSession(ctx, &models.BaseStationSessionCreateRequest{
		BaseStationID: basestationID, TenantID: tenantID, SnBsUuid: uuid.New(), SnScUuid: uuid.New(),
		ConnectionId: &connID, CanResume: true, IsNetworkWide: true,
		ScEui: models.EUI{0x70, 0xb3, 0xd5, 0x9c, 0xd0, 0x00, 0x0f, 0x99},
	})
	require.NoError(t, err)
	require.NoError(t, sessions.MarkDisconnected(ctx, tenantID, created.ID, connID))
	assert.True(t, resume.resumes(created.SnBsUuid), "a session this release begins approved resumes while approved")

	withdrawn, changed, err := stations.SetNetworkApproval(ctx, bsEUI, false)
	require.NoError(t, err)
	assert.True(t, changed)
	assert.False(t, withdrawn.IsNetworkApproved)
	assert.False(t, resume.resumes(created.SnBsUuid), "a withdrawn approval ends the resume")
	claim := "conn-claim"
	claimed, err := sessions.ActivateSessionIfResumable(ctx, tenantID, created.ID, &models.BaseStationSessionUpdateRequest{ConnectionId: &claim})
	require.NoError(t, err)
	assert.False(t, claimed, "nor can a connect that found it earlier claim it")

	_, _, err = stations.SetNetworkApproval(ctx, bsEUI, true)
	require.NoError(t, err)
	issued := models.IssuedCertificate{CACertificate: "ca", Certificate: "cert", SealedKey: "sealed", Fingerprint: "fingerprint-199-reissued", ExpiresAt: time.Now().Add(time.Hour)}
	_, err = stations.StoreIssuedCertificate(ctx, tenantID+1, basestationID, issued)
	require.ErrorIs(t, err, storage.ErrNotFound, "another tenant's issuance stores nothing")
	wasApproved, err := stations.StoreIssuedCertificate(ctx, tenantID, basestationID, issued)
	require.NoError(t, err)
	assert.True(t, wasApproved)
	reissued, err := stations.GetByEUIGlobal(ctx, bsEUI)
	require.NoError(t, err)
	assert.False(t, reissued.IsNetworkApproved, "a reissued certificate withdraws the approval in the same write")
	require.NotNil(t, reissued.TLSCertFingerprint)
	assert.Equal(t, issued.Fingerprint, *reissued.TLSCertFingerprint)
	wasApproved, err = stations.StoreIssuedCertificate(ctx, tenantID, basestationID, issued)
	require.NoError(t, err)
	assert.False(t, wasApproved)

	_, _, err = stations.SetNetworkApproval(ctx, []byte{0x70, 0xb3, 0xd5, 0x9c, 0xd0, 0x00, 0x09, 0x99}, true)
	require.ErrorIs(t, err, storage.ErrNotFound)
	err = stations.Update(ctx, tenantID, basestationID, map[string]interface{}{"is_network_approved": true})
	require.ErrorIs(t, err, storage.ErrUnknownUpdateColumn, "a station update never approves it")

	h.stepDown()
	assert.False(t, h.columnExists("basestations", "is_network_approved"))
}
