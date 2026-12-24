package postgres

import (
	"bytes"
	"context"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Kiloiot/kilo-service-center/KC-DB/storage"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/testsupport"
	"github.com/Kiloiot/kilo-service-center/pkg/clock"
	"github.com/Kiloiot/kilo-service-center/pkg/logger"
	"github.com/Kiloiot/kilo-service-center/pkg/testutil"
)

// pendingJoinTestTimeout bounds the two stations racing for one reservation.
const pendingJoinTestTimeout = 30 * time.Second

var joinTestKey = []byte{0xA1, 0xA2, 0xA3, 0xA4, 0xA5, 0xA6, 0xA7, 0xA8, 0xA9, 0xAA, 0xAB, 0xAC, 0xAD, 0xAE, 0xAF, 0xB0}

func (f *activationFixture) reservation(station, operation int64, attachCnt uint32) models.JoinReservation {
	return models.JoinReservation{
		TenantID: activationTestTenant, EndpointID: f.endpoint.ID, AttachCnt: attachCnt,
		BaseStationSessionID: station, OperationID: operation, SessionKey: joinTestKey, AttachRecord: []byte(`{}`),
	}
}

// inJoinTx runs fn in a transaction that holds the endpoint row, as an attach does.
func (f *activationFixture) inJoinTx(ctx context.Context, t *testing.T, fn func(*PendingJoinRepository, *EndPointRepository) error) error {
	t.Helper()
	tx, err := f.db.BeginTxx(ctx, nil)
	require.NoError(t, err)
	if _, err := lockEndpointSetup(ctx, tx, testsupport.TestCipher(), activationTestTenant, f.endpoint.ID); err != nil {
		_ = tx.Rollback()
		return err
	}
	endpoints := &EndPointRepository{db: tx, cipher: testsupport.TestCipher(), clock: clock.SystemClock{}}
	if err := fn(NewPendingJoinRepository(tx, testsupport.TestCipher(), clock.SystemClock{}), endpoints); err != nil {
		_ = tx.Rollback()
		return err
	}
	return tx.Commit()
}

func (f *activationFixture) reserve(t *testing.T, in models.JoinReservation) (join *models.PendingJoin, err error) {
	t.Helper()
	err = f.inJoinTx(testutil.TestContext(), t, func(joins *PendingJoinRepository, _ *EndPointRepository) error {
		var reserveErr error
		join, reserveErr = joins.Reserve(testutil.TestContext(), in)
		return reserveErr
	})
	return join, err
}

func (f *activationFixture) joinStatuses(t *testing.T) []string {
	t.Helper()
	var statuses []string
	require.NoError(t, f.db.Select(&statuses, `SELECT status FROM pending_joins WHERE endpoint_id = $1 ORDER BY id`, f.endpoint.ID))
	return statuses
}

func TestPendingJoin_ReservesForOneStation(t *testing.T) {
	f := newActivationFixture(t)
	first, err := f.reserve(t, f.reservation(10, 1, 5))
	require.NoError(t, err)
	assert.Equal(t, models.JoinReserved, first.Status)
	assert.Equal(t, int64(1), first.SetupNumber)
	assert.Equal(t, joinTestKey, first.SessionKey)

	var sealed []byte
	require.NoError(t, f.db.Get(&sealed, `SELECT session_key FROM pending_joins WHERE id = $1`, first.ID))
	assert.NotEqual(t, joinTestKey, sealed, "the key is stored sealed")

	_, err = f.reserve(t, f.reservation(11, 1, 5))
	require.ErrorIs(t, err, storage.ErrJoinInProgress, "another station with the same join")
	_, err = f.reserve(t, f.reservation(11, 2, 4))
	require.ErrorIs(t, err, storage.ErrJoinInProgress, "another station with an older join")

	again, err := f.reserve(t, f.reservation(10, 1, 5))
	require.NoError(t, err)
	assert.Equal(t, first.ID, again.ID, "the holder resumes its own reservation")
	assert.Equal(t, []string{"reserved"}, f.joinStatuses(t))
}

func TestPendingJoin_ANewerJoinReplacesTheOlderOnce(t *testing.T) {
	f := newActivationFixture(t)
	older, err := f.reserve(t, f.reservation(10, 1, 5))
	require.NoError(t, err)
	newer, err := f.reserve(t, f.reservation(11, 7, 6))
	require.NoError(t, err)
	assert.NotEqual(t, older.ID, newer.ID)
	assert.Equal(t, []string{"replaced", "reserved"}, f.joinStatuses(t))

	err = f.inJoinTx(testutil.TestContext(), t, func(joins *PendingJoinRepository, _ *EndPointRepository) error {
		_, heldErr := joins.HeldBy(testutil.TestContext(), activationTestTenant, f.endpoint.ID, 10, 1)
		return heldErr
	})
	require.ErrorIs(t, err, storage.ErrJoinNotCurrent, "the late completion of the older join changes nothing")

	var keys int
	require.NoError(t, f.db.Get(&keys, `SELECT count(*) FROM pending_joins WHERE status = 'replaced' AND session_key IS NOT NULL`))
	assert.Zero(t, keys, "an ended join keeps no key")
}

func TestPendingJoin_TwoStationsAtOnceOneWins(t *testing.T) {
	f := newActivationFixture(t)
	ctx, cancel := context.WithTimeout(testutil.TestContext(), pendingJoinTestTimeout)
	defer cancel()
	start := make(chan struct{})
	errs := make([]error, 2)
	var wg sync.WaitGroup
	for i := range errs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			errs[i] = f.inJoinTx(ctx, t, func(joins *PendingJoinRepository, _ *EndPointRepository) error {
				_, err := joins.Reserve(ctx, f.reservation(int64(20+i), int64(i+1), 9))
				return err
			})
		}()
	}
	close(start)
	wg.Wait()

	failures := 0
	for _, err := range errs {
		if err != nil {
			require.ErrorIs(t, err, storage.ErrJoinInProgress)
			failures++
		}
	}
	assert.Equal(t, 1, failures, "exactly one station answers the join")
	assert.Equal(t, []string{"reserved"}, f.joinStatuses(t))
}

func TestPendingJoin_ASetupChangeEndsTheReservation(t *testing.T) {
	f := newActivationFixture(t)
	_, err := f.reserve(t, f.reservation(10, 1, 5))
	require.NoError(t, err)

	endpoint := f.stored(t)
	endpoint.NwkSnKey, endpoint.NwkSnKeyEdit = activationOtherKey, models.KeyReplaced
	require.NoError(t, f.endpoints.Update(testutil.TestContext(), endpoint))
	assert.Equal(t, []string{"cancelled"}, f.joinStatuses(t))

	err = f.inJoinTx(testutil.TestContext(), t, func(joins *PendingJoinRepository, _ *EndPointRepository) error {
		_, heldErr := joins.HeldBy(testutil.TestContext(), activationTestTenant, f.endpoint.ID, 10, 1)
		return heldErr
	})
	require.ErrorIs(t, err, storage.ErrJoinNotCurrent)

	renamed := f.stored(t)
	renamed.Name = "Activation-renamed-again"
	_, err = f.reserve(t, f.reservation(10, 2, 6))
	require.NoError(t, err)
	require.NoError(t, f.endpoints.Update(testutil.TestContext(), renamed))
	assert.Equal(t, []string{"cancelled", "reserved"}, f.joinStatuses(t), "a rename leaves the reservation")
}

func TestPendingJoin_CompletesOnce(t *testing.T) {
	f := newActivationFixture(t)
	_, err := f.reserve(t, f.reservation(10, 1, 5))
	require.NoError(t, err)

	complete := func() error {
		return f.inJoinTx(testutil.TestContext(), t, func(joins *PendingJoinRepository, endpoints *EndPointRepository) error {
			held, err := joins.HeldBy(testutil.TestContext(), activationTestTenant, f.endpoint.ID, 10, 1)
			if err != nil {
				return err
			}
			if err := joins.Complete(testutil.TestContext(), held); err != nil {
				return err
			}
			_, err = endpoints.AdvanceSession(testutil.TestContext(), activationTestTenant, f.endpoint.ID)
			return err
		})
	}
	require.NoError(t, complete())
	require.ErrorIs(t, complete(), storage.ErrJoinNotCurrent, "a second completion finds nothing to complete")
	assert.Equal(t, int64(1), f.stored(t).SessionNumber, "the session counted once")
	assert.Equal(t, []string{"completed"}, f.joinStatuses(t))
}

func TestAdvanceSession_EndsTheApprovalAndWaitsForAReading(t *testing.T) {
	f := newActivationFixture(t)
	ctx := testutil.TestContext()
	require.NoError(t, f.activations.StartDraining(ctx, f.approval(t)))

	number, err := f.endpoints.AdvanceSession(ctx, activationTestTenant, f.endpoint.ID)
	require.NoError(t, err)
	assert.Equal(t, int64(1), number)
	stored := f.stored(t)
	assert.Equal(t, models.RulesPrevious, stored.RulesStatus, "a join while draining returns the endpoint to the previous rules")
	assert.Nil(t, stored.SessionFirstReadingAt)
	_, err = f.activations.Approval(ctx, activationTestTenant, f.endpoint.ID)
	require.ErrorIs(t, err, storage.ErrNotFound, "the approval was for the session before")

	marked, err := f.endpoints.MarkFirstReading(ctx, activationTestTenant, f.endpoint.ID, 0, time.Now())
	require.NoError(t, err)
	assert.False(t, marked, "a reading of an older session proves nothing")
	for _, want := range []bool{true, false} {
		marked, err = f.endpoints.MarkFirstReading(ctx, activationTestTenant, f.endpoint.ID, 1, time.Now())
		require.NoError(t, err)
		assert.Equal(t, want, marked)
	}
	assert.NotNil(t, f.stored(t).SessionFirstReadingAt)
}

func TestPendingJoins_DownScriptRefusesOpenReservations(t *testing.T) {
	f := newActivationFixture(t)
	script, err := os.ReadFile("../../migrations/000203_pending_joins.down.sql")
	require.NoError(t, err)
	_, err = f.reserve(t, f.reservation(10, 1, 5))
	require.NoError(t, err)

	tx, err := f.db.BeginTxx(testutil.TestContext(), nil)
	require.NoError(t, err)
	_, err = tx.Exec(string(script))
	assert.Error(t, err, "open reservations the previous release cannot complete")
	_ = tx.Rollback()

	_, err = f.db.Exec(`UPDATE pending_joins SET status = 'cancelled', session_key = NULL, ended_at = NOW()`)
	require.NoError(t, err)
	tx, err = f.db.BeginTxx(testutil.TestContext(), nil)
	require.NoError(t, err)
	_, err = tx.Exec(`ALTER TABLE uplink_candidates DROP COLUMN proven_join_id`)
	require.NoError(t, err)
	_, err = tx.Exec(string(script))
	require.NoError(t, err)
	require.NoError(t, tx.Rollback())
}

func TestPendingJoins_PurgeKeepsRecentJoins(t *testing.T) {
	f := newActivationFixture(t)
	ctx := testutil.TestContext()
	_, err := f.reserve(t, f.reservation(10, 1, 5))
	require.NoError(t, err)
	_, err = f.reserve(t, f.reservation(11, 2, 6))
	require.NoError(t, err)
	joins := NewPendingJoinRepository(f.db, testsupport.TestCipher(), clock.SystemClock{})

	purged, err := joins.PurgeEnded(ctx, time.Now().Add(-time.Hour))
	require.NoError(t, err)
	assert.Zero(t, purged)
	purged, err = joins.PurgeEnded(ctx, time.Now().Add(time.Hour))
	require.NoError(t, err)
	assert.Equal(t, int64(1), purged, "the ended join goes, the reserved one stays")
	assert.Equal(t, []string{"reserved"}, f.joinStatuses(t))
}

func TestSendOnlyEndpointNeedsAPermanentKeyOnTheNewRules(t *testing.T) {
	f := newActivationFixture(t)
	ctx := testutil.TestContext()
	active := f.endpoints.StartingOn(models.RulesActive)

	sendOnly := &models.EndPoint{
		EUI: models.EUI{0x70, 0xB3, 0xD5, 0x67, 0x70, 0xAA, 0x02, 0x09}, Name: "Send-only", TenantID: activationTestTenant,
		NwkSnKey: activationTestKey, Tags: map[string]string{},
	}
	assert.ErrorIs(t, active.Create(ctx, sendOnly), storage.ErrSendOnlyNeedsPermanentKey)

	sendOnly.PreAttach = true
	require.NoError(t, active.Create(ctx, sendOnly))

	sendOnly.PreAttach = false
	assert.ErrorIs(t, active.Update(ctx, sendOnly), storage.ErrSendOnlyNeedsPermanentKey)
	stored, err := f.endpoints.GetByEUI(ctx, activationTestTenant, sendOnly.EUI[:])
	require.NoError(t, err)
	assert.True(t, stored.PreAttach, "the refused save changed nothing")
}

func (f *activationFixture) keepChain(t *testing.T, check byte) {
	t.Helper()
	require.NoError(t, NewApplicationSessionKeyRepository(f.db, testsupport.TestCipher()).Save(testutil.TestContext(), &models.ApplicationSessionKey{
		EndpointID: f.endpoint.ID, TenantID: activationTestTenant, AppKeyCheck: bytes.Repeat([]byte{check}, 32), AttachCnt: 5, SessionKey: joinTestKey,
	}))
}

func (f *activationFixture) chainRows(t *testing.T) int {
	t.Helper()
	var rows int
	require.NoError(t, f.db.Get(&rows, `SELECT count(*) FROM application_session_keys WHERE endpoint_id = $1`, f.endpoint.ID))
	return rows
}

func TestEraseApplicationKey_NeedsTheNewRulesAndAChain(t *testing.T) {
	f := newActivationFixture(t)
	ctx := testutil.TestContext()
	_, err := f.db.Exec(`UPDATE endpoints SET app_key = $3 WHERE tenant_id = $1 AND id = $2`, activationTestTenant, f.endpoint.ID, joinTestKey)
	require.NoError(t, err)
	hasKey := func() bool {
		var present bool
		require.NoError(t, f.db.Get(&present, `SELECT app_key IS NOT NULL FROM endpoints WHERE id = $1`, f.endpoint.ID))
		return present
	}

	require.NoError(t, f.endpoints.EraseApplicationKey(ctx, activationTestTenant, f.endpoint.ID))
	assert.True(t, hasKey(), "the previous rules keep the key")

	_, err = f.db.Exec(`UPDATE endpoints SET rules_status = 'active' WHERE id = $1`, f.endpoint.ID)
	require.NoError(t, err)
	require.NoError(t, f.endpoints.EraseApplicationKey(ctx, activationTestTenant, f.endpoint.ID))
	assert.True(t, hasKey(), "without a chain the key is all there is")

	f.keepChain(t, 1)
	require.NoError(t, f.endpoints.EraseApplicationKey(ctx, activationTestTenant, f.endpoint.ID))
	assert.False(t, hasKey())
}

func TestMarkApplicationKeyNeedsNew_KeepsTheChain(t *testing.T) {
	f := newActivationFixture(t)
	ctx := testutil.TestContext()
	_, err := f.db.Exec(`UPDATE endpoints SET app_key = $3, application_key_status = 'ready' WHERE tenant_id = $1 AND id = $2`,
		activationTestTenant, f.endpoint.ID, joinTestKey)
	require.NoError(t, err)
	f.keepChain(t, 1)

	require.NoError(t, f.endpoints.MarkApplicationKeyNeedsNew(ctx, activationTestTenant, f.endpoint.ID))

	var state string
	require.NoError(t, f.db.Get(&state, `SELECT application_key_status FROM endpoints WHERE id = $1`, f.endpoint.ID))
	assert.Equal(t, string(models.ApplicationKeyNeedsNewKey), state)
	assert.Equal(t, 1, f.chainRows(t))
}

func TestChangeEndpointSetup_ANewTypedKeyDropsTheChainAndTheSameKeyDoesNot(t *testing.T) {
	f := newActivationFixture(t)
	ctx := testutil.TestContext()
	stored := f.stored(t)
	stored.AppKey, stored.AppKeyEdit = joinTestKey, models.KeyReplaced
	require.NoError(t, f.endpoints.Update(ctx, stored))
	f.keepChain(t, 1)
	_, err := f.db.Exec(`UPDATE endpoints SET app_key = NULL WHERE id = $1`, f.endpoint.ID)
	require.NoError(t, err)
	setup := f.stored(t).SetupNumber

	again := f.stored(t)
	again.AppKey, again.AppKeyEdit = append([]byte{}, joinTestKey...), models.KeyReplaced
	again.AppKeyCheck = bytes.Repeat([]byte{1}, 32)
	require.NoError(t, f.endpoints.Update(ctx, again))
	assert.Equal(t, 1, f.chainRows(t), "a key already held changes nothing")
	assert.Equal(t, setup, f.stored(t).SetupNumber)
	assert.Equal(t, models.KeyUnchanged, again.AppKeyOutcome)

	fresh := f.stored(t)
	fresh.AppKey, fresh.AppKeyEdit = append([]byte{}, joinTestKey...), models.KeyReplaced
	fresh.AppKey[0] ^= 0xFF
	fresh.AppKeyCheck = bytes.Repeat([]byte{2}, 32)
	require.NoError(t, f.endpoints.Update(ctx, fresh))
	assert.Zero(t, f.chainRows(t), "an old chain can never be continued with a new key")
	assert.Equal(t, setup+1, f.stored(t).SetupNumber)
}

func TestArchivalPurgesEndedJoins(t *testing.T) {
	f := newActivationFixture(t)
	_, err := f.reserve(t, f.reservation(10, 1, 5))
	require.NoError(t, err)
	_, err = f.reserve(t, f.reservation(11, 2, 6))
	require.NoError(t, err)

	purged, err := NewArchivalService(f.db.DB, logger.NewNop(), clock.SystemClock{}).PurgeEndedJoins(testutil.TestContext(), time.Now().Add(time.Hour))

	require.NoError(t, err)
	assert.Equal(t, int64(1), purged)
}
