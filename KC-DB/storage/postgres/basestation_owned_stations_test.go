package postgres

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
	"github.com/Kiloiot/kilo-service-center/pkg/clock"
	"github.com/Kiloiot/kilo-service-center/pkg/logger"
	"github.com/Kiloiot/kilo-service-center/pkg/testutil"
)

func TestBaseStationRepository_OwnedStations_NamesOnlyTheTenantsOwn(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping integration test")
	}
	db := setupBaseStationTestDB(t)
	createTestTenant(t, db, 100, "TestTenant100")
	createTestTenant(t, db, 200, "TestTenant200")
	repo := NewBaseStationRepository(db, clock.SystemClock{}, logger.Get())
	ctx := testutil.TestContext()
	own := models.EUI{0x70, 0xB3, 0xD5, 0x9C, 0xD0, 0x00, 0x01, 0x01}
	foreign := models.EUI{0x70, 0xB3, 0xD5, 0x9C, 0xD0, 0x00, 0x02, 0x01}
	unknown := models.EUI{0x70, 0xB3, 0xD5, 0x9C, 0xD0, 0x00, 0x03, 0x01}
	for _, bs := range []*models.BaseStation{
		{EUI: own, TenantID: 100, Name: "TestOwned-own", ConnectionType: models.ConnectionTypeBSSCI, ServiceCenterURL: testServiceCenterURLPtr()},
		{EUI: foreign, TenantID: 200, Name: "TestOwned-foreign", ConnectionType: models.ConnectionTypeBSSCI, ServiceCenterURL: testServiceCenterURLPtr()},
	} {
		require.NoError(t, repo.Create(ctx, bs))
	}

	owned, err := repo.OwnedStations(ctx, 100, []uint64{own.ToUint64(), foreign.ToUint64(), unknown.ToUint64()})
	require.NoError(t, err)
	require.Len(t, owned, 1)
	assert.Equal(t, own, owned[0].EUI)
	assert.Equal(t, "TestOwned-own", owned[0].Name)
	assert.NotZero(t, owned[0].ID)

	owned, err = repo.OwnedStations(ctx, 200, []uint64{own.ToUint64(), foreign.ToUint64()})
	require.NoError(t, err)
	require.Len(t, owned, 1)
	assert.Equal(t, foreign, owned[0].EUI)
	assert.Equal(t, "TestOwned-foreign", owned[0].Name)

	owned, err = repo.OwnedStations(ctx, 100, nil)
	require.NoError(t, err)
	assert.Empty(t, owned)
}
