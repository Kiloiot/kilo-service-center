package postgres

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Kiloiot/kilo-service-center/KC-DB/storage"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
	"github.com/Kiloiot/kilo-service-center/pkg/clock"
	"github.com/Kiloiot/kilo-service-center/pkg/logger"
	"github.com/Kiloiot/kilo-service-center/pkg/testutil"
)

const (
	issuedCertTestTenant = int64(481)
	issuedCertTestBsEUI  = uint64(0x70B3D59CD0000481)
)

// An issued certificate is stored on the station of its own tenant only:
// another tenant's issuance for the same station id stores nothing.
func TestStoreIssuedCertificate_StoresOnlyForTheStationsTenant(t *testing.T) {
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
	issued := models.IssuedCertificate{
		CACertificate: "ca", Certificate: "cert", SealedKey: "sealed", Fingerprint: "issued-key", ExpiresAt: time.Now().Add(time.Hour),
	}

	require.ErrorIs(t, repo.StoreIssuedCertificate(ctx, issuedCertTestTenant+1, station.ID, issued), storage.ErrNotFound,
		"another tenant's issuance stores nothing")
	untouched, err := repo.GetByEUIGlobal(ctx, eui[:])
	require.NoError(t, err)
	assert.Nil(t, untouched.TLSCertFingerprint)

	require.NoError(t, repo.StoreIssuedCertificate(ctx, issuedCertTestTenant, station.ID, issued))
	stored, err := repo.GetByEUIGlobal(ctx, eui[:])
	require.NoError(t, err)
	require.NotNil(t, stored.TLSCertFingerprint)
	assert.Equal(t, issued.Fingerprint, *stored.TLSCertFingerprint)
	require.NotNil(t, stored.TLSCertificate)
	assert.Equal(t, issued.Certificate, *stored.TLSCertificate)
}
