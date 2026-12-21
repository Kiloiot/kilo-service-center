package postgres

import (
	"database/sql"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
	"github.com/Kiloiot/kilo-service-center/pkg/clock"
	"github.com/Kiloiot/kilo-service-center/pkg/logger"
	"github.com/Kiloiot/kilo-service-center/pkg/testutil"
)

const (
	issuedCertTestTenant = int64(481)
	issuedCertTestBsEUI  = uint64(0x70B3D59CD0000481)
	issuedCertTestWait   = 300 * time.Millisecond
)

type storeResult struct {
	wasApproved bool
	err         error
}

// An administrator's approval that holds the station's row while a reissued
// certificate is being stored is withdrawn by that store once it commits, and
// the store reports the station was approved.
func TestStoreIssuedCertificate_WithdrawsAnApprovalThatCommitsWhileItWaits(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping integration test")
	}
	db, cleanup := SetupPostgresContainer(t)
	t.Cleanup(cleanup)
	createTestTenant(t, db, issuedCertTestTenant, "IssuedCertificate")
	repo := NewBaseStationRepository(db, clock.SystemClock{}, logger.Get())
	ctx := testutil.TestContext()

	var eui models.EUI
	copy(eui[:], eui64Bytes(issuedCertTestBsEUI))
	require.NoError(t, repo.Create(ctx, &models.BaseStation{
		EUI: eui, TenantID: issuedCertTestTenant, Name: "issued-certificate",
		ConnectionType: models.ConnectionTypeBSSCI, ServiceCenterURL: testServiceCenterURLPtr(),
	}))
	station, err := repo.GetByEUI(ctx, issuedCertTestTenant, eui[:])
	require.NoError(t, err)
	pinned, err := repo.UpdateTLSFingerprintIfBlank(ctx, issuedCertTestTenant, station.ID, "approved-key")
	require.NoError(t, err)
	require.True(t, pinned)

	approval, err := db.BeginTxx(ctx, nil)
	require.NoError(t, err)
	t.Cleanup(func() {
		if err := approval.Rollback(); err != nil && !errors.Is(err, sql.ErrTxDone) {
			t.Errorf("rollback: %v", err)
		}
	})
	var current, hasCertificate bool
	require.NoError(t, approval.QueryRowxContext(ctx, sqlLockNetworkApproval, eui[:]).Scan(&current, &hasCertificate))
	_, err = approval.ExecContext(ctx, sqlSetNetworkApproval, eui[:], true)
	require.NoError(t, err)

	stored := make(chan storeResult, 1)
	go func() {
		wasApproved, err := repo.StoreIssuedCertificate(ctx, issuedCertTestTenant, station.ID, models.IssuedCertificate{
			SealedKey: "sealed", Fingerprint: "reissued-key", ExpiresAt: time.Now().Add(time.Hour),
		})
		stored <- storeResult{wasApproved: wasApproved, err: err}
	}()
	select {
	case result := <-stored:
		t.Fatalf("the store did not wait for the approval holding the row: %+v", result)
	case <-time.After(issuedCertTestWait):
	}
	require.NoError(t, approval.Commit())

	result := <-stored
	require.NoError(t, result.err)
	assert.True(t, result.wasApproved, "the store reports the approval it withdrew")
	after, err := repo.GetByEUIGlobal(ctx, eui[:])
	require.NoError(t, err)
	assert.False(t, after.IsNetworkApproved, "the reissued certificate is not approved")
	require.NotNil(t, after.TLSCertFingerprint)
	assert.Equal(t, "reissued-key", *after.TLSCertFingerprint)
}
