package postgres

import (
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/mioty"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
	"github.com/Kiloiot/kilo-service-center/pkg/testutil"
)

func TestARemovedEndpointLeavesItsOpenReadingToItsOwner(t *testing.T) {
	f := newTransmissionFixture(t)
	ctx := testutil.TestContext()
	arrived, err := f.store.Arrive(ctx, f.copyFrom(0, 1, 7, "a"), nil)
	require.NoError(t, err)

	_, err = f.db.ExecContext(ctx, sqlDeleteEndpointByTenant, transmissionTenant, mioty.EUI64Bytes(transmissionEpEui))
	require.NoError(t, err)
	seedUplinkEndpoint(t, f.db, transmissionTenant, transmissionEpEui)
	f.settleAfterDeadline(t, f.store, settlementFunc(func(in *models.SettlementInput) (*models.SettlementPlan, error) {
		require.True(t, in.Transmission.EndpointRemoved())
		return &models.SettlementPlan{Status: models.TransmissionUnresolved}, nil
	}))

	var kept models.Transmission
	require.NoError(t, f.db.Get(&kept, `SELECT reading_id, tenant_id, ep_eui, status FROM uplink_transmissions WHERE endpoint_id IS NULL`))
	assert.Equal(t, arrived.ReadingID, kept.ReadingID)
	assert.Equal(t, transmissionTenant, kept.TenantID)
	assert.Equal(t, mioty.EUI64Bytes(transmissionEpEui), kept.EpEUI[:])
	assert.Equal(t, models.TransmissionUnresolved, kept.Status)
	assert.Equal(t, 1, f.count(t, `SELECT COUNT(*) FROM uplink_candidates`))
	assert.Zero(t, f.count(t, `SELECT COUNT(*) FROM messages`))
	assert.Zero(t, f.count(t, `SELECT COUNT(*) FROM packet_counter_states`))
}

func TestARemovedOwnerTakesItsTransmissionsAlong(t *testing.T) {
	f := newTransmissionFixture(t)
	ctx := testutil.TestContext()
	_, err := f.store.Arrive(ctx, f.copyFrom(0, 1, 7, "a"), nil)
	require.NoError(t, err)
	_, err = f.db.ExecContext(ctx, `DELETE FROM tenants WHERE id = $1`, transmissionTenant)
	require.NoError(t, err)
	assert.Zero(t, f.count(t, `SELECT COUNT(*) FROM uplink_transmissions`))
}

func TestAReadingKeepsTheNumberItWasSentWith(t *testing.T) {
	f := newTransmissionFixture(t)
	ctx := testutil.TestContext()
	_, err := f.store.Arrive(ctx, f.copyFrom(0, 1, 7, "a"), nil)
	require.NoError(t, err)
	_, err = f.db.ExecContext(ctx, `UPDATE endpoints SET ep_eui = $1, setup_number = setup_number + 1 WHERE id = $2`, mioty.EUI64Bytes(transmissionEpEui+1), f.endpointID)
	require.NoError(t, err)
	f.settleAfterDeadline(t, f.store, firstCandidate{})
	var sent []byte
	require.NoError(t, f.db.Get(&sent, `SELECT ep_eui FROM messages`))
	assert.Equal(t, mioty.EUI64Bytes(transmissionEpEui), sent)
}

func TestHasOpenReading(t *testing.T) {
	f := newTransmissionFixture(t)
	ctx := testutil.TestContext()
	open := func(tenantID int64) bool {
		answer, err := f.store.HasOpenReading(ctx, tenantID, mioty.EUI64Bytes(transmissionEpEui))
		require.NoError(t, err)
		return answer
	}
	assert.False(t, open(transmissionTenant))
	_, err := f.store.Arrive(ctx, f.copyFrom(0, 1, 7, "a"), nil)
	require.NoError(t, err)
	assert.True(t, open(transmissionTenant))
	assert.False(t, open(transmissionTenant+1))
	f.settleAfterDeadline(t, f.store, firstCandidate{})
	assert.False(t, open(transmissionTenant))
}

func TestAnOftenPostponedTransmissionStaysPostponable(t *testing.T) {
	f := newTransmissionFixture(t)
	ctx := testutil.TestContext()
	_, err := f.store.Arrive(ctx, f.copyFrom(0, 1, 7, "a"), nil)
	require.NoError(t, err)
	_, err = f.db.ExecContext(ctx, `UPDATE uplink_transmissions SET attempt_count = 5000`)
	require.NoError(t, err)
	f.clock.Advance(mioty.TransmissionCollectionInterval + time.Millisecond)
	broken := errors.New("cannot be decided")
	_, err = f.store.SettleNext(ctx, settlementFunc(func(*models.SettlementInput) (*models.SettlementPlan, error) { return nil, broken }), nil)
	require.ErrorIs(t, err, broken)
	settled, err := f.store.SettleNext(ctx, firstCandidate{}, nil)
	require.NoError(t, err)
	assert.Nil(t, settled)
	assert.Equal(t, 5001, f.count(t, `SELECT attempt_count FROM uplink_transmissions`))
}
