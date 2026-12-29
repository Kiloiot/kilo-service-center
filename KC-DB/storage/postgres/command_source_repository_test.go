package postgres

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Kiloiot/kilo-service-center/KC-DB/storage"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
	"github.com/Kiloiot/kilo-service-center/pkg/testutil"
)

func TestCommandSource_ChangingItRaisesTheRevisionAndClosesTheCounter(t *testing.T) {
	f := newActivationFixture(t)
	ctx := testutil.TestContext()
	sources := NewCommandSourceRepository(f.db)
	counters := NewApplicationKeyCounterRepository(f.db)
	fp := keyFingerprint(9)

	_, err := sources.Get(ctx, activationTestTenant, f.endpoint.ID, fp)
	assert.ErrorIs(t, err, storage.ErrNotFound)

	own := &models.CommandSource{EndpointID: f.endpoint.ID, TenantID: activationTestTenant, KeyFingerprint: fp, Type: models.SourceKiloCenter}
	changed, err := sources.Set(ctx, own)
	require.NoError(t, err)
	assert.True(t, changed)
	assert.Equal(t, int64(1), own.Revision)
	number, _, err := counters.Reserve(ctx, fp, models.CounterDownlink)
	require.NoError(t, err, "the first source of KiloCenter itself leaves the counter open")
	assert.Zero(t, number)

	changed, err = sources.Set(ctx, &models.CommandSource{EndpointID: f.endpoint.ID, TenantID: activationTestTenant, KeyFingerprint: fp, Type: models.SourceKiloCenter})
	require.NoError(t, err)
	assert.False(t, changed, "repeating the decision changes nothing")

	center := &models.CommandSource{
		EndpointID: f.endpoint.ID, TenantID: activationTestTenant, KeyFingerprint: fp,
		Type: models.SourceApplicationCenter, ACEUI: []byte{1, 2, 3, 4, 5, 6, 7, 8},
	}
	changed, err = sources.Set(ctx, center)
	require.NoError(t, err)
	assert.True(t, changed)
	assert.Equal(t, int64(2), center.Revision)
	_, _, err = counters.Reserve(ctx, fp, models.CounterDownlink)
	assert.ErrorIs(t, err, storage.ErrCounterUnproven, "another party may have used numbers")

	stored, err := sources.Get(ctx, activationTestTenant, f.endpoint.ID, fp)
	require.NoError(t, err)
	assert.Equal(t, models.SourceApplicationCenter, stored.Type)
	assert.Equal(t, int64(2), stored.Revision)

	changed, err = sources.Set(ctx, &models.CommandSource{EndpointID: f.endpoint.ID, TenantID: activationTestTenant + 1, KeyFingerprint: fp, Type: models.SourceKiloCenter})
	require.NoError(t, err)
	assert.False(t, changed, "another tenant cannot change the source")
	stored, err = sources.Get(ctx, activationTestTenant, f.endpoint.ID, fp)
	require.NoError(t, err)
	assert.Equal(t, models.SourceApplicationCenter, stored.Type)
}

func TestDownlinkHolds_NameAndLiftTheReasonOfPendingCommands(t *testing.T) {
	f := newActivationFixture(t)
	ctx := testutil.TestContext()
	holds := NewDownlinkHolds(f.db)

	status, err := holds.RulesStatus(ctx, activationTestTenant, f.endpoint.EUI[:])
	require.NoError(t, err)
	assert.Equal(t, models.RulesPrevious, status)
	_, err = holds.RulesStatus(ctx, activationTestTenant, make([]byte, 8))
	assert.ErrorIs(t, err, storage.ErrNotFound)

	f.queueDownlink(t, "pending")
	f.queueDownlink(t, "queued")
	require.NoError(t, holds.Hold(ctx, activationTestTenant, f.endpoint.EUI[:], models.HoldDraining))
	reasonOf := func(status string) *string {
		var reason *string
		require.NoError(t, f.db.Get(&reason, `SELECT hold_reason FROM downlink_queue WHERE ep_eui = $1 AND status = $2`, f.endpoint.EUI[:], status))
		return reason
	}
	require.NotNil(t, reasonOf("pending"))
	assert.Equal(t, string(models.HoldDraining), *reasonOf("pending"))
	assert.Nil(t, reasonOf("queued"), "a command already with a station is not touched")

	require.NoError(t, holds.Release(ctx, activationTestTenant, f.endpoint.EUI[:], models.HoldSourceChanged))
	assert.NotNil(t, reasonOf("pending"), "another reason is not lifted")
	require.NoError(t, holds.Release(ctx, activationTestTenant, f.endpoint.EUI[:], models.HoldDraining))
	assert.Nil(t, reasonOf("pending"))
}

func TestDownlinkHolds_ReleaseWritesNothingWhenNothingIsHeld(t *testing.T) {
	f := newActivationFixture(t)
	ctx := testutil.TestContext()
	holds := NewDownlinkHolds(f.db)
	f.queueDownlink(t, "pending")
	version := func() string {
		var xmin string
		require.NoError(t, f.db.Get(&xmin, `SELECT xmin::text FROM downlink_queue WHERE ep_eui = $1`, f.endpoint.EUI[:]))
		return xmin
	}
	before := version()
	require.NoError(t, holds.Release(ctx, activationTestTenant, f.endpoint.EUI[:], models.HoldDraining))
	assert.Equal(t, before, version(), "a row nobody holds is not rewritten")
	require.NoError(t, holds.Hold(ctx, activationTestTenant, f.endpoint.EUI[:], models.HoldDraining))
	held := version()
	require.NoError(t, holds.Hold(ctx, activationTestTenant, f.endpoint.EUI[:], models.HoldDraining))
	assert.Equal(t, held, version(), "naming the same reason again is not a write either")
}
