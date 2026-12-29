package bssciservices

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/applayer"
	pkgblueprint "github.com/Kiloiot/kilo-service-center/KC-Core/pkg/blueprint"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/bssci"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/logger"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/testutil"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
	"github.com/Kiloiot/kilo-service-center/pkg/clock"
)

type joinTestTx struct {
	*persistTx
	reservation    *models.PendingJoin
	held           *models.PendingJoin
	reserveErr     error
	heldErr        error
	reservationErr error
	completed      []*models.PendingJoin
	endpoint       *models.EndPoint
	uses           *stubKeyUse
	chain          memoryChain
	advancesSeen   []int
	needsNew       int
	restated       int
	confirmations  []models.StationConfirmation
	erased         int
}

func (t *joinTestTx) GetEndpoint(context.Context, int64, int64) (*models.EndPoint, error) {
	t.advancesSeen = append(t.advancesSeen, len(t.endpoints.advances))
	copied := *t.endpoint
	return &copied, nil
}

func (t *joinTestTx) GetApplicationSessionKey(ctx context.Context, tenantID, endpointID int64) (*models.ApplicationSessionKey, error) {
	return t.chain.Get(ctx, tenantID, endpointID)
}

func (t *joinTestTx) SaveApplicationSessionKey(ctx context.Context, key *models.ApplicationSessionKey) error {
	return t.chain.Save(ctx, key)
}

func (t *joinTestTx) DeleteApplicationSessionKey(context.Context, int64, int64) error {
	t.chain.reached = nil
	return nil
}

func (t *joinTestTx) MarkApplicationKeyNeedsNew(context.Context, int64, int64) error {
	t.needsNew++
	return nil
}

func (t *joinTestTx) EraseApplicationKey(context.Context, int64, int64) error {
	t.erased++
	return nil
}

func (t *joinTestTx) ReserveJoin(_ context.Context, in models.JoinReservation) (*models.PendingJoin, error) {
	if t.reserveErr != nil {
		return nil, t.reserveErr
	}
	t.reservation = &models.PendingJoin{TenantID: in.TenantID, EndpointID: in.EndpointID, BaseStationSessionID: in.BaseStationSessionID, SessionKey: in.SessionKey, AttachRecord: in.AttachRecord}
	return t.reservation, nil
}

func (t *joinTestTx) ReservedJoin(context.Context, int64, int64) (*models.PendingJoin, error) {
	if t.reservationErr != nil {
		return nil, t.reservationErr
	}
	return t.reservation, nil
}

func (t *joinTestTx) JoinHeldBy(context.Context, int64, int64, int64, int64) (*models.PendingJoin, error) {
	return t.held, t.heldErr
}

func (t *joinTestTx) CompleteJoin(_ context.Context, j *models.PendingJoin) error {
	t.completed = append(t.completed, j)
	return nil
}

func (t *joinTestTx) RestateEndpointStatus(context.Context, int64, int64, string) (bool, error) {
	t.restated++
	return true, nil
}

func (t *joinTestTx) ConfirmStationAttachment(_ context.Context, c models.StationConfirmation) (bool, error) {
	t.confirmations = append(t.confirmations, c)
	return true, nil
}

type stubKeyUse struct {
	use   pkgblueprint.KeyUse
	err   error
	calls int
}

func (s *stubKeyUse) KeyUseOfEndpoint(context.Context, int64, int64) (pkgblueprint.KeyUse, error) {
	s.calls++
	return s.use, s.err
}

type joinTestRunner struct{ tx *joinTestTx }

func (r joinTestRunner) Run(_ context.Context, fn func(JoinTx) error) error { return fn(r.tx) }

func newJoinFixture(t *testing.T) (*JoinReservationStore, *joinTestTx) {
	t.Helper()
	_, ptx := newPersistFixture()
	uses := &stubKeyUse{}
	tx := &joinTestTx{persistTx: ptx, endpoint: &models.EndPoint{ID: 42, TenantID: 7}, uses: uses}
	joins, err := NewJoinReservations(joinTestRunner{tx: tx}, noPrimaryStation{}, uses, clock.SystemClock{}, logger.NewNop())
	require.NoError(t, err)
	return joins, tx
}

func TestReserveJoin_LeavesTheEndpointUntouched(t *testing.T) {
	joins, tx := newJoinFixture(t)

	err := joins.ReserveJoin(testutil.TestContext(), bssci.JoinReservation{
		Record: bssci.AttachSessionRecord{TenantID: 7, EndpointID: 42, AttachCnt: 3, EncryptedKey: []byte{9, 9}},
	})

	require.NoError(t, err)
	require.NotNil(t, tx.reservation)
	assert.Equal(t, []byte{9, 9}, tx.reservation.SessionKey, "the key is held with the reservation")
	assert.Empty(t, tx.endpoints.restarts)
	assert.Empty(t, tx.endpoints.advances)
	assert.Nil(t, tx.sessions.created)
}

func TestReserveJoin_AnotherStationHoldsIt(t *testing.T) {
	joins, tx := newJoinFixture(t)
	tx.reserveErr = storage.ErrJoinInProgress

	err := joins.ReserveJoin(testutil.TestContext(), bssci.JoinReservation{Record: bssci.AttachSessionRecord{TenantID: 7, EndpointID: 42}})

	assert.ErrorIs(t, err, bssci.ErrJoinInProgress)
}

func TestCompleteJoin_WritesTheReservedJoinOnce(t *testing.T) {
	joins, tx := newJoinFixture(t)
	require.NoError(t, joins.ReserveJoin(testutil.TestContext(), bssci.JoinReservation{
		Record: bssci.AttachSessionRecord{TenantID: 7, EndpointID: 42, AttachCnt: 3, EncryptedKey: []byte{9, 9}},
	}))
	tx.held = tx.reservation

	done, err := joins.CompleteJoin(testutil.TestContext(), bssci.JoinCompletion{TenantID: 7, EndpointID: 42})

	require.NoError(t, err)
	assert.True(t, done)
	require.NotNil(t, tx.sessions.created, "the endpoint session is written at completion")
	assert.Len(t, tx.endpoints.advances, 1, "the session number advances once")
	assert.Len(t, tx.completed, 1)
}

func TestCompleteJoin_RecordsThatTheCarryingStationHoldsTheNewSession(t *testing.T) {
	joins, tx := newJoinFixture(t)
	require.NoError(t, joins.ReserveJoin(testutil.TestContext(), bssci.JoinReservation{
		Record:               bssci.AttachSessionRecord{TenantID: 7, EndpointID: 42, AttachCnt: 3, EncryptedKey: []byte{9, 9}},
		BaseStationSessionID: 88,
	}))
	tx.held = tx.reservation

	_, err := joins.CompleteJoin(testutil.TestContext(), bssci.JoinCompletion{TenantID: 7, EndpointID: 42})

	require.NoError(t, err)
	assert.Equal(t, 1, tx.restated, "the attachment is decided in the join's own transaction")
	require.Len(t, tx.confirmations, 1)
	assert.Equal(t, int64(88), tx.confirmations[0].BaseStationSessionID)
	assert.Equal(t, models.DecisionAttached, tx.confirmations[0].Decision)
}

func TestCompleteJoin_EndedReservationWritesNothing(t *testing.T) {
	joins, tx := newJoinFixture(t)
	tx.heldErr = storage.ErrJoinNotCurrent

	done, err := joins.CompleteJoin(testutil.TestContext(), bssci.JoinCompletion{TenantID: 7, EndpointID: 42})

	require.NoError(t, err)
	assert.False(t, done)
	assert.Nil(t, tx.sessions.created)
	assert.Empty(t, tx.endpoints.advances)
	assert.Empty(t, tx.completed)
}

func TestReservedJoin_ReadsTheJoinWithoutChangingAnything(t *testing.T) {
	joins, tx := newJoinFixture(t)
	require.NoError(t, joins.ReserveJoin(testutil.TestContext(), bssci.JoinReservation{
		Record: bssci.AttachSessionRecord{TenantID: 7, EndpointID: 42, EncryptedKey: []byte{9, 9}},
	}))

	held, err := joins.ReservedJoin(testutil.TestContext(), 7, 42)

	require.NoError(t, err)
	require.NotNil(t, held)
	assert.Equal(t, []byte{9, 9}, held.SessionKey)
	assert.Empty(t, tx.completed)
	assert.Empty(t, tx.endpoints.advances)
}

func TestReservedJoin_NoReservationIsNil(t *testing.T) {
	joins, tx := newJoinFixture(t)
	tx.reservationErr = storage.ErrNotFound

	held, err := joins.ReservedJoin(testutil.TestContext(), 7, 42)

	require.NoError(t, err)
	assert.Nil(t, held)
}

func TestCompleteReserved_WritesTheJoinInTheCallersTransaction(t *testing.T) {
	joins, tx := newJoinFixture(t)
	require.NoError(t, joins.ReserveJoin(testutil.TestContext(), bssci.JoinReservation{
		Record: bssci.AttachSessionRecord{TenantID: 7, EndpointID: 42, AttachCnt: 3},
	}))

	done, err := joins.CompleteReserved(testutil.TestContext(), tx, 7, 42, pkgblueprint.KeyUse{})

	require.NoError(t, err)
	assert.True(t, done)
	assert.Len(t, tx.completed, 1)
	assert.Len(t, tx.endpoints.advances, 1)
}

func TestCompleteReserved_NothingReservedWritesNothing(t *testing.T) {
	joins, tx := newJoinFixture(t)
	tx.reservationErr = storage.ErrNotFound

	done, err := joins.CompleteReserved(testutil.TestContext(), tx, 7, 42, pkgblueprint.KeyUse{})

	require.NoError(t, err)
	assert.False(t, done)
	assert.Empty(t, tx.completed)
}

func TestCompleteJoin_ReadsTheFormerAttachmentBeforeItIsOverwritten(t *testing.T) {
	joins, tx := newJoinFixture(t)
	tx.endpoint = &models.EndPoint{ID: 42, TenantID: 7, ApplicationKeyStatus: models.ApplicationKeyReady}
	require.NoError(t, joins.ReserveJoin(testutil.TestContext(), bssci.JoinReservation{
		Record: bssci.AttachSessionRecord{TenantID: 7, EndpointID: 42, AttachCnt: 3, EncryptedKey: []byte{9, 9}},
	}))
	tx.held = tx.reservation

	_, err := joins.CompleteJoin(testutil.TestContext(), bssci.JoinCompletion{TenantID: 7, EndpointID: 42})

	require.NoError(t, err)
	require.NotEmpty(t, tx.advancesSeen)
	assert.Zero(t, tx.advancesSeen[0], "the former attachment is read before the join writes its own")
}

func TestCompleteJoin_AKeyThatCannotBeSteppedStillCompletesTheJoin(t *testing.T) {
	joins, tx := newJoinFixture(t)
	tx.uses.use = pkgblueprint.KeyUse{Known: true, Rolling: true}
	attachCnt := uint32(3)
	tx.endpoint = &models.EndPoint{ID: 42, TenantID: 7, ApplicationKeyStatus: models.ApplicationKeyReady, AppKey: make([]byte, 16), AttachCnt: &attachCnt}
	tx.chain.reached = &models.ApplicationSessionKey{AppKeyCheck: applayer.KeyCheckValue(tx.endpoint.AppKey), AttachCnt: 0xFFFFFE, SessionKey: make([]byte, 16)}
	require.NoError(t, joins.ReserveJoin(testutil.TestContext(), bssci.JoinReservation{
		Record: bssci.AttachSessionRecord{TenantID: 7, EndpointID: 42, AttachCnt: 3, EncryptedKey: []byte{9, 9}},
	}))
	tx.held = tx.reservation

	done, err := joins.CompleteJoin(testutil.TestContext(), bssci.JoinCompletion{TenantID: 7, EndpointID: 42})

	require.NoError(t, err)
	assert.True(t, done)
	assert.Len(t, tx.completed, 1)
	assert.Equal(t, 1, tx.needsNew)
}

func TestCompleteJoin_ReadsTheDefinitionBeforeTheTransactionAndAnUnreadableOneDoesNotBlockTheJoin(t *testing.T) {
	_, ptx := newPersistFixture()
	tx := &joinTestTx{persistTx: ptx, endpoint: &models.EndPoint{ID: 42, TenantID: 7}}
	uses := &stubKeyUse{err: errSessionKeyTestStore}
	var readInsideTransaction bool
	runner := orderedRunner{tx: tx, onRun: func() { readInsideTransaction = uses.calls == 0 }}
	joins, err := NewJoinReservations(runner, noPrimaryStation{}, uses, clock.SystemClock{}, logger.NewNop())
	require.NoError(t, err)
	require.NoError(t, joins.ReserveJoin(testutil.TestContext(), bssci.JoinReservation{
		Record: bssci.AttachSessionRecord{TenantID: 7, EndpointID: 42, AttachCnt: 3, EncryptedKey: []byte{9, 9}},
	}))
	tx.held = tx.reservation
	readInsideTransaction = false
	runner.onRun = func() { readInsideTransaction = uses.calls == 0 }

	done, err := joins.CompleteJoin(testutil.TestContext(), bssci.JoinCompletion{TenantID: 7, EndpointID: 42})

	require.NoError(t, err)
	assert.True(t, done, "the join completes although the definition could not be read")
	assert.False(t, readInsideTransaction, "the definition is read before the transaction opens")
	assert.Zero(t, tx.erased)
}

type orderedRunner struct {
	tx    *joinTestTx
	onRun func()
}

func (r orderedRunner) Run(_ context.Context, fn func(JoinTx) error) error {
	r.onRun()
	return fn(r.tx)
}

func TestCompleteReserved_AJoinOfAnotherSetupNoLongerStands(t *testing.T) {
	joins, tx := newJoinFixture(t)
	tx.endpoint = &models.EndPoint{ID: 42, TenantID: 7, SetupNumber: 2}
	require.NoError(t, joins.ReserveJoin(testutil.TestContext(), bssci.JoinReservation{
		Record: bssci.AttachSessionRecord{TenantID: 7, EndpointID: 42, AttachCnt: 3},
	}))
	tx.reservation.SetupNumber = 1

	done, err := joins.CompleteReserved(testutil.TestContext(), tx, 7, 42, pkgblueprint.KeyUse{})

	require.NoError(t, err)
	assert.False(t, done)
	assert.Empty(t, tx.completed)
	assert.Empty(t, tx.endpoints.advances)
}
