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

const (
	historyStatusSuccess = "success"
	historyStatusFailed  = "failed"

	activeFailedCount    = 1
	activeSuccessCount   = 3
	archivedFailedCount  = 1
	archivedSuccessCount = 2
)

// TestCountDecodeHistory_CountsTheOwnersUplinksByOutcome: active and archived
// uplinks are counted apart, an uplink without a format counts under the default
// format 0 it is stored with, and another owner's uplinks never count.
func TestCountDecodeHistory_CountsTheOwnersUplinksByOutcome(t *testing.T) {
	f := newUplinkStoreFixture(t)
	repo := NewMessageRepository(f.db, clock.SystemClock{}, logger.Get())
	ctx := testutil.TestContext()
	format := uint8(0)
	store := func(tenant int64, epEui uint64, cnt uint32, status string, format *uint8) {
		req := uplinkRequest(tenant, epEui, uplinkStoreBsEuiOne, cnt, []byte{byte(cnt)}, models.DeliveryChannelSCACI)
		req.Message.DecodeStatus, req.Message.Format = status, format
		_, err := f.store.Persist(ctx, req)
		require.NoError(t, err)
	}
	store(uplinkStoreTenantA, uplinkStoreEpEui, 1, historyStatusSuccess, &format)
	store(uplinkStoreTenantA, uplinkStoreEpEui, 2, historyStatusSuccess, &format)
	store(uplinkStoreTenantA, uplinkStoreEpEui, 3, historyStatusFailed, nil)
	store(uplinkStoreTenantB, uplinkStoreEpEuiB, 4, historyStatusSuccess, &format)
	_, err := NewArchivalService(f.db.DB, logger.Get(), testutil.NewFakeClock(clock.SystemClock{}.Now().Add(uplinkStoreLateArrival))).
		ArchiveOldMessages(ctx, 0)
	require.NoError(t, err)
	store(uplinkStoreTenantA, uplinkStoreEpEui, 5, historyStatusSuccess, &format)

	counts, err := repo.CountDecodeHistory(ctx, uplinkStoreTenantA)
	require.NoError(t, err)

	known := int16(format)
	assert.Equal(t, []models.DecodeHistoryCount{
		{Source: models.DecodeHistoryMessages, Status: historyStatusFailed, Format: &known, Count: activeFailedCount},
		{Source: models.DecodeHistoryMessages, Status: historyStatusSuccess, Format: &known, Count: activeSuccessCount},
		{Source: models.DecodeHistoryArchive, Status: historyStatusFailed, Format: &known, Count: archivedFailedCount},
		{Source: models.DecodeHistoryArchive, Status: historyStatusSuccess, Format: &known, Count: archivedSuccessCount},
	}, counts)
}
