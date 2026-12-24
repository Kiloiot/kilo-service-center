package postgres

import (
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Kiloiot/kilo-service-center/KC-DB/storage"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
	"github.com/Kiloiot/kilo-service-center/pkg/clock"
	"github.com/Kiloiot/kilo-service-center/pkg/testutil"
)

const testStationEUI = uint64(0x70B3D5677000AA01)

func queueCommand(t *testing.T, f *activationFixture) int64 {
	t.Helper()
	var queID int64
	err := f.db.QueryRowx(`
		INSERT INTO downlink_queue (ep_eui, tenant_id, payload, priority, status, organization_id, format, dl_rx_stat_qry, earliest_at, latest_at)
		VALUES ($1, $2, $3, 1, 'pending', $4, 0, false, now(), now() + interval '1 hour') RETURNING que_id`,
		f.endpoint.EUI[:], activationTestTenant, []byte{1, 2, 3}, uuid.New()).Scan(&queID)
	require.NoError(t, err)
	return queID
}

// prepareOnce is one dispatcher pass: lock the setup, then the first pending command, reserve it and record the attempt.
func prepareOnce(f *activationFixture) (attemptID int64, err error) {
	ctx := testutil.TestContext()
	tx, err := f.db.BeginTxx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	setup, err := (&EndPointRepository{db: tx, cipher: f.endpoints.cipher}).LockSetup(ctx, activationTestTenant, f.endpoint.ID)
	if err != nil {
		return 0, err
	}
	reservations := &DownlinkReservations{db: tx, clock: clock.SystemClock{}}
	dl, err := reservations.LockNextPendingDownlink(ctx, activationTestTenant, f.endpoint.EUI[:])
	if err != nil {
		return 0, err
	}
	if err := reservations.ReserveLockedDownlink(ctx, dl, activationTestTenant, testStationEUI); err != nil {
		return 0, err
	}
	attempt := &models.DownlinkAttempt{
		TenantID: activationTestTenant, DownlinkID: dl.ID, EndpointID: f.endpoint.ID, SetupNumber: setup.SetupNumber,
		SessionNumber: setup.SessionNumber, Payload: []byte{9},
	}
	repo := NewDownlinkAttemptRepository(tx)
	if err := repo.Insert(ctx, attempt); err != nil {
		return 0, err
	}
	if _, err := repo.HandOver(ctx, activationTestTenant, attempt.ID, []byte{1, 2, 3, 4, 5, 6, 7, 8}, 0); err != nil {
		return 0, err
	}
	return attempt.ID, tx.Commit()
}

func TestPreparation_TwoDispatchersMakeOneAttempt(t *testing.T) {
	f := newActivationFixture(t)
	f.endpoint.ID = f.stored(t).ID
	queueCommand(t, f)

	const dispatchers = 2
	results := make(chan error, dispatchers)
	var wg sync.WaitGroup
	for i := 0; i < dispatchers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := prepareOnce(f)
			results <- err
		}()
	}
	wg.Wait()
	close(results)

	var won, lost int
	for err := range results {
		if err == nil {
			won++
		} else {
			assert.ErrorIs(t, err, storage.ErrNotFound)
			lost++
		}
	}
	assert.Equal(t, 1, won)
	assert.Equal(t, 1, lost)
	var attempts int
	require.NoError(t, f.db.Get(&attempts, `SELECT COUNT(*) FROM downlink_transmissions`))
	assert.Equal(t, 1, attempts)
}

func TestAttempt_NumbersRiseAndOnlyAPreparedAttemptMoves(t *testing.T) {
	f := newActivationFixture(t)
	endpointID := f.stored(t).ID
	queueCommand(t, f)
	ctx := testutil.TestContext()
	reservations := &DownlinkReservations{db: f.db, clock: clock.SystemClock{}}
	dl, err := reservations.LockNextPendingDownlink(ctx, activationTestTenant, f.endpoint.EUI[:])
	require.NoError(t, err)
	repo := NewDownlinkAttemptRepository(f.db)

	first := &models.DownlinkAttempt{TenantID: activationTestTenant, DownlinkID: dl.ID, EndpointID: endpointID, SetupNumber: 1, Payload: []byte{1}}
	require.NoError(t, repo.Insert(ctx, first))
	moved, err := repo.GiveUp(ctx, activationTestTenant, first.ID, models.AttemptPrepared)
	require.NoError(t, err)
	assert.True(t, moved)
	moved, err = repo.HandOver(ctx, activationTestTenant, first.ID, nil, 0)
	require.NoError(t, err)
	assert.False(t, moved, "a burned attempt never reaches a station")

	second := &models.DownlinkAttempt{TenantID: activationTestTenant, DownlinkID: dl.ID, EndpointID: endpointID, SetupNumber: 1, Payload: []byte{2}}
	require.NoError(t, repo.Insert(ctx, second))
	assert.Equal(t, 2, second.Attempt)
	latest, err := repo.Latest(ctx, activationTestTenant, dl.ID)
	require.NoError(t, err)
	assert.Equal(t, second.ID, latest.ID)
	assert.True(t, latest.Open())
}

func TestSetHold_NamesAndLiftsTheReasonOfAPendingCommand(t *testing.T) {
	f := newActivationFixture(t)
	queID := queueCommand(t, f)
	ctx := testutil.TestContext()
	reservations := &DownlinkReservations{db: f.db, clock: clock.SystemClock{}}

	require.NoError(t, reservations.SetHold(ctx, activationTestTenant, queID, models.HoldWindowNotProvable))
	dl, err := reservations.LockNextPendingDownlink(ctx, activationTestTenant, f.endpoint.EUI[:])
	require.NoError(t, err)
	assert.Equal(t, string(models.HoldWindowNotProvable), dl.HoldReason)

	require.NoError(t, reservations.SetHold(ctx, activationTestTenant, queID, ""))
	dl, err = reservations.LockNextPendingDownlink(ctx, activationTestTenant, f.endpoint.EUI[:])
	require.NoError(t, err)
	assert.Empty(t, dl.HoldReason)
}
