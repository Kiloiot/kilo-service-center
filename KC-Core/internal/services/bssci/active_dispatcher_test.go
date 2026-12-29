package bssciservices

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/bssci"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/testutil"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/mioty"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

var (
	errTestWriteFailed = errors.New("write failed")
	activeNow          = time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
)

type steppingClock struct{ now time.Time }

func (c *steppingClock) Now() time.Time { return c.now }

type fakeCommandPreparation struct{ prepared *PreparedCommand }

func (f fakeCommandPreparation) Prepare(context.Context, PrepareRequest) (*PreparedCommand, error) {
	return f.prepared, nil
}

type fakeAttemptLifecycle struct {
	handOverMoves bool
	handOverErr   error
	onHandOver    func()
	handedOver    int
	burned        int
	withdrawn     int
	operations    []int64
}

func (f *fakeAttemptLifecycle) HandOver(context.Context, int64, int64, []byte, int64) (bool, error) {
	f.handedOver++
	if f.onHandOver != nil {
		f.onHandOver()
	}
	return f.handOverMoves, f.handOverErr
}

func (f *fakeAttemptLifecycle) GiveUp(_ context.Context, _, _ int64, from models.AttemptStatus) (bool, error) {
	if from == models.AttemptPrepared {
		f.burned++
	} else {
		f.withdrawn++
	}
	return true, nil
}

func (f *fakeAttemptLifecycle) RecordOperation(_ context.Context, _, _, operationID int64) error {
	f.operations = append(f.operations, operationID)
	return nil
}

type fakeQueueConfirmer struct {
	statuses []mioty.DLQueueStatus
	queued   int
}

func (f *fakeQueueConfirmer) UpdateDownlinkStatus(_ context.Context, _ string, status mioty.DLQueueStatus, _ *uuid.UUID) error {
	f.statuses = append(f.statuses, status)
	return nil
}

func (f *fakeQueueConfirmer) MarkReservedAsQueued(context.Context, uint64, int64, uint64, int64, *uint32, *uuid.UUID) error {
	f.queued++
	return nil
}

type fakeWindowClaims struct {
	released int
	// heldByAnotherReception makes every claim lose, as the second station's copy of a telegram does.
	heldByAnotherReception bool
}

func (f *fakeWindowClaims) ClaimDownlinkWindow(context.Context, int64, string) (bool, error) {
	return !f.heldByAnotherReception, nil
}

func (f *fakeWindowClaims) ReleaseDownlinkWindow(context.Context, int64, string) error {
	f.released++
	return nil
}

type activeHarness struct {
	dispatcher bssci.DownlinkDispatcher
	attempts   *fakeAttemptLifecycle
	queue      *fakeQueueConfirmer
	windows    *fakeWindowClaims
	clock      *steppingClock
	sends      int
}

func newActiveHarness(t *testing.T, latest *time.Time, sendOp int64, sendErr error) *activeHarness {
	t.Helper()
	counter := int64(41)
	kind := models.PacketCounterNetwork
	prepared := &PreparedCommand{
		Downlink: &storage.DownlinkMessage{ID: 9, QueID: 11},
		Attempt:  &models.DownlinkAttempt{ID: 5, Counter: &counter, CounterKind: &kind, LatestHandoverAt: latest, Payload: []byte{1}},
		Counted:  true,
	}
	h := &activeHarness{
		attempts: &fakeAttemptLifecycle{handOverMoves: true}, queue: &fakeQueueConfirmer{}, windows: &fakeWindowClaims{},
		clock: &steppingClock{now: activeNow},
	}
	send := func(string, uint64, [][]byte, int64, float32, bool, []int64, uint8, bool, bool, bool, bool, int64, *uuid.UUID, bool) (int64, error) {
		h.sends++
		return sendOp, sendErr
	}
	dispatcher, err := NewActiveDispatcher(&mockLoggerForDispatch{}, fakeCommandPreparation{prepared}, h.attempts, h.queue, h.windows, send, h.clock)
	require.NoError(t, err)
	h.dispatcher = dispatcher
	return h
}

func (h *activeHarness) offer(t *testing.T) (bool, error) {
	t.Helper()
	return h.dispatcher.DispatchIfAvailable(testutil.TestContext(), 7, &bssci.Session{Bidirectional: true}, 99, "reading", false)
}

func TestActiveDispatcher_ACommandInTimeIsHandedOverThenWrittenAndQueued(t *testing.T) {
	latest := activeNow.Add(time.Second)
	h := newActiveHarness(t, &latest, 77, nil)
	ok, err := h.offer(t)
	require.NoError(t, err)
	assert.True(t, ok)
	assert.Equal(t, 1, h.attempts.handedOver)
	assert.Equal(t, []int64{77}, h.attempts.operations)
	assert.Equal(t, 1, h.queue.queued)
}

func TestActiveDispatcher_AnEndpointThatChangedBeforeTheHandoverGetsNothingWrittenAndTheCommandWaits(t *testing.T) {
	latest := activeNow.Add(time.Second)
	h := newActiveHarness(t, &latest, 77, nil)
	h.attempts.handOverMoves = false
	ok, err := h.offer(t)
	require.NoError(t, err)
	assert.False(t, ok)
	assert.Zero(t, h.sends)
	assert.Equal(t, 1, h.attempts.burned)
	assert.Equal(t, 1, h.windows.released)
}

func TestActiveDispatcher_TheTimeIsCheckedAfterTheHandoverNotBeforeIt(t *testing.T) {
	latest := activeNow.Add(time.Second)
	h := newActiveHarness(t, &latest, 77, nil)
	h.attempts.onHandOver = func() { h.clock.now = latest.Add(time.Nanosecond) }
	ok, err := h.offer(t)
	require.NoError(t, err)
	assert.False(t, ok)
	assert.Zero(t, h.sends, "a handover that waited past the limit writes nothing")
	assert.Equal(t, 1, h.attempts.withdrawn)
}

func TestActiveDispatcher_TheLimitItselfStillWrites(t *testing.T) {
	latest := activeNow
	h := newActiveHarness(t, &latest, 77, nil)
	ok, err := h.offer(t)
	require.NoError(t, err)
	assert.True(t, ok)
	assert.Equal(t, 1, h.sends)
}

func TestActiveDispatcher_AFailureBeforeAnyOperationExistsWithdrawsTheAttemptAndReturnsTheCommand(t *testing.T) {
	latest := activeNow.Add(time.Second)
	h := newActiveHarness(t, &latest, 0, errTestWriteFailed)
	ok, err := h.offer(t)
	require.ErrorIs(t, err, errTestWriteFailed)
	assert.False(t, ok)
	assert.Equal(t, 1, h.attempts.withdrawn)
	assert.Equal(t, 1, h.windows.released)
}

func TestActiveDispatcher_AFailedWriteWithAnOperationLeavesTheAttemptUncertainAndKeepsTheWindow(t *testing.T) {
	latest := activeNow.Add(time.Second)
	h := newActiveHarness(t, &latest, 77, errTestWriteFailed)
	ok, err := h.offer(t)
	require.ErrorIs(t, err, errTestWriteFailed)
	assert.False(t, ok)
	assert.Zero(t, h.attempts.withdrawn)
	assert.Zero(t, h.attempts.burned)
	assert.Empty(t, h.queue.statuses, "the command stays reserved")
	assert.Zero(t, h.windows.released)
	assert.Equal(t, []int64{77}, h.attempts.operations)
}

func TestActiveDispatcher_ACommandWaitsForAReadingAndNeverGoesOutOnAQueueRequest(t *testing.T) {
	latest := activeNow.Add(time.Second)
	h := newActiveHarness(t, &latest, 77, nil)
	ok, err := h.dispatcher.DispatchQueue(testutil.TestContext(), 7, uuid.New(), &bssci.Session{Bidirectional: true}, 11, 99)
	require.NoError(t, err)
	assert.False(t, ok)
	assert.Zero(t, h.sends)
}

// errorCountingLogger counts the error-level lines a dispatcher writes.
type errorCountingLogger struct {
	mockLoggerForDispatch
	errors int
}

func (l *errorCountingLogger) ErrorContext(context.Context, string, ...interface{}) { l.errors++ }

func TestActiveDispatcher_TheSecondStationsCopyOfATelegramLosesTheWindowQuietly(t *testing.T) {
	h := newActiveHarness(t, nil, 77, nil)
	h.windows.heldByAnotherReception = true
	log := &errorCountingLogger{}
	dispatcher, err := NewActiveDispatcher(log, fakeCommandPreparation{&PreparedCommand{}}, h.attempts, h.queue, h.windows,
		func(string, uint64, [][]byte, int64, float32, bool, []int64, uint8, bool, bool, bool, bool, int64, *uuid.UUID, bool) (int64, error) {
			h.sends++
			return 77, nil
		}, h.clock)
	require.NoError(t, err)

	ok, err := dispatcher.DispatchIfAvailable(testutil.TestContext(), 7, &bssci.Session{Bidirectional: true}, 99, "reading", false)

	require.NoError(t, err, "losing the window is expected, not a failure")
	assert.False(t, ok)
	assert.Zero(t, log.errors, "nothing is logged as an error")
	assert.Zero(t, h.sends)
	assert.Zero(t, h.attempts.handedOver)
	assert.Zero(t, h.windows.released, "the other reception keeps the claim it holds")
}
