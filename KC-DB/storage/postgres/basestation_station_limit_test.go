package postgres

import (
	"sync"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Kiloiot/kilo-service-center/KC-DB/storage"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
	"github.com/Kiloiot/kilo-service-center/pkg/clock"
	"github.com/Kiloiot/kilo-service-center/pkg/logger"
	"github.com/Kiloiot/kilo-service-center/pkg/testutil"
)

const (
	limitTenant      = 710
	limitOtherTenant = 711
	limitRacers      = 12
)

func stationOf(tenant int64, last byte) *models.BaseStation {
	return &models.BaseStation{
		EUI:              models.EUI{0x71, 0, 0, 0, 0, 0, 0, last},
		TenantID:         tenant,
		Name:             "TestLimit-station",
		ConnectionType:   models.ConnectionTypeBSSCI,
		ServiceCenterURL: testServiceCenterURLPtr(),
	}
}

func TestBaseStationRepository_CreateWithinLimit_TheLastSlotGoesToExactlyOneOfManyConcurrentCreates(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping integration test")
	}
	db := setupBaseStationTestDB(t)
	createTestTenant(t, db, limitTenant, "TestLimitTenant")
	defer cleanupBaseStationTestData(t, db, "TestLimit%")
	repo := NewBaseStationRepository(db, clock.SystemClock{}, logger.Get())
	ctx := testutil.TestContext()
	require.NoError(t, repo.CreateWithinLimit(ctx, stationOf(limitTenant, 1), 2))

	var created, refused atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < limitRacers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			switch err := repo.CreateWithinLimit(ctx, stationOf(limitTenant, byte(10+i)), 2); err {
			case nil:
				created.Add(1)
			case storage.ErrStationLimitReached:
				refused.Add(1)
			default:
				t.Errorf("unexpected error: %v", err)
			}
		}(i)
	}
	wg.Wait()

	assert.EqualValues(t, 1, created.Load(), "one slot was left")
	assert.EqualValues(t, limitRacers-1, refused.Load())
	var held int
	require.NoError(t, db.Get(&held, "SELECT count(*) FROM basestations WHERE tenant_id = $1", limitTenant))
	assert.Equal(t, 2, held)
}

func TestBaseStationRepository_CreateWithinLimit_ZeroRefusesNothingAndACompanyAboveTheLimitKeepsItsStations(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping integration test")
	}
	db := setupBaseStationTestDB(t)
	createTestTenant(t, db, limitTenant, "TestLimitTenant")
	createTestTenant(t, db, limitOtherTenant, "TestLimitOther")
	defer cleanupBaseStationTestData(t, db, "TestLimit%")
	repo := NewBaseStationRepository(db, clock.SystemClock{}, logger.Get())
	ctx := testutil.TestContext()
	for i := byte(1); i <= 3; i++ {
		require.NoError(t, repo.CreateWithinLimit(ctx, stationOf(limitTenant, i), 0), "limit 0 counts only")
	}

	assert.ErrorIs(t, repo.CreateWithinLimit(ctx, stationOf(limitTenant, 9), 2), storage.ErrStationLimitReached,
		"a company above the limit gets no new station")
	require.NoError(t, repo.CreateWithinLimit(ctx, stationOf(limitOtherTenant, 20), 2), "another company has its own count")

	var held int
	require.NoError(t, db.Get(&held, "SELECT count(*) FROM basestations WHERE tenant_id = $1", limitTenant))
	assert.Equal(t, 3, held, "nothing was removed")
}
