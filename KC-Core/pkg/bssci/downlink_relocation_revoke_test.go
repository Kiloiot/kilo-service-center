package bssci_test

import (
	"context"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	bssci "github.com/Kiloiot/kilo-service-center/KC-Core/pkg/bssci"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/bssci/testutil"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/logger"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/scheduler"
	kctestutil "github.com/Kiloiot/kilo-service-center/KC-Core/pkg/testutil"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/mioty"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

// revocableQueue adds to the station queue the revoke of a downlink in the
// queue and at the station holding it, as the store ends them.
type revocableQueue struct{ *stationQueue }

func (q revocableQueue) GetDownlinkByRevocation(_ context.Context, revocation storage.DownlinkRevocation) (*storage.DownlinkMessage, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	for _, row := range q.rows {
		if row.message.QueID == revocation.QueID {
			downlink := row.message
			downlink.BsEui, downlink.Status, downlink.EPEUI = row.holder, row.status, mioty.FormatEUI64(row.epEUI)
			return &downlink, nil
		}
	}
	return nil, storage.ErrNotFound
}

func (revocableQueue) ListStationRevocations(context.Context, uint64) ([]*storage.DownlinkMessage, error) {
	return nil, nil
}

func (q revocableQueue) RevokeDownlink(_ context.Context, revocation storage.DownlinkRevocation) (bool, error) {
	return q.revoke(revocation.QueID, revocation.Station), nil
}

// revoke ends the downlink revoked while it is pending, or held at the
// station when one is named.
func (q revocableQueue) revoke(queID int64, station *uint64) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	for _, row := range q.rows {
		if row.message.QueID != queID {
			continue
		}
		held := station != nil && row.holder == *station &&
			(row.status == mioty.DLQueueStatusQueued || row.status == mioty.DLQueueStatusReserved)
		if (station == nil && row.status == mioty.DLQueueStatusPending) || held {
			row.status = mioty.DLQueueStatusRevoked
			return true
		}
	}
	return false
}

// revokeAnswers ends the downlink revoked when its holder confirms a dlDataRev
// or refuses it as not held.
type revokeAnswers struct {
	bssci.DownlinkService
	queue revocableQueue
}

func (a revokeAnswers) ProcessRevokeResponse(_ context.Context, session *bssci.Session, opID int64, queueID int64, _ uint64) (map[string]interface{}, bool, error) {
	station := session.BaseStationEUI
	return map[string]interface{}{"command": mioty.CmdDLDataRevokeComplete, "opId": opID}, a.queue.revoke(queueID, &station), nil
}

func (a revokeAnswers) ProcessRevokeRefusal(_ context.Context, session *bssci.Session, refusal bssci.RevokeRefusal) (bool, error) {
	if refusal.Code != bssci.POSIX_ENOENT {
		return false, nil
	}
	station := session.BaseStationEUI
	return a.queue.revoke(refusal.QueueID, &station), nil
}

// newRevocableRoute is the relocation route on which the owner revokes the
// downlink and the holder's answers to every dlDataRev are recorded.
func newRevocableRoute(t *testing.T) relocationRoute {
	t.Helper()
	route := newRelocationRoute(t)
	queue := revocableQueue{route.queue}
	route.server.SetDownlinkQueueStore(queue)
	route.server.SetDownlinkRevocationStore(queue)
	route.server.SetDownlinkService(revokeAnswers{queue: queue})
	route.server.SetRevokeNotHeldCodes([]int{bssci.POSIX_ENOENT})
	return route
}

// ownerRevokes revokes the downlink as its owner does.
func (r relocationRoute) ownerRevokes(t *testing.T) uint64 {
	t.Helper()
	bsEUI, err := r.server.RevokeDownlink(kctestutil.TestContext(), scheduler.DownlinkRef{TenantID: ulTestTenantID, QueID: relocatedDownlink})
	require.NoError(t, err)
	return bsEUI
}

// assertRevokedNotMoved checks the downlink ended revoked at its holder and
// was sent to no other station.
func (r relocationRoute) assertRevokedNotMoved(t *testing.T) {
	t.Helper()
	assert.Equal(t, mioty.DLQueueStatusRevoked, r.queue.row(relocatedDownlink).status, "the owner's revoke ends the downlink")
	assert.Empty(t, sentQueueIDs(t, r.hearTx), "a revoked downlink is sent to no other station")
	assert.Empty(t, r.requeues.queueIDs(), "a revoked downlink does not return to the queue")
}

func (r relocationRoute) revokeInitiatedEvents() int {
	var count int
	for _, event := range r.events.CapturedEvents() {
		if event.EventType == models.EventTypeDLDataRevokeInitiated {
			count++
		}
	}
	return count
}

// BSSCI §5.13: an owner who revokes a downlink while its holder is asked to
// give it up for relocation revokes it; the relocation dlDataRev in flight
// becomes the revocation, recorded so a resumed session keeps it, and the
// holder's answer ends the downlink instead of moving it.
func TestOwnerRevokeDuringRelocationRevokesTheDownlink(t *testing.T) {
	route := newRevocableRoute(t)
	opID := route.heardElsewhere(t)

	assert.Equal(t, ulTestBsEui2, route.ownerRevokes(t))
	assert.Equal(t, 1, revokeCount(route.holderTx), "the dlDataRev in flight is not sent again")
	assert.NotContains(t, route.server.PendingOperationMetadata(route.holder, opID), "relocation",
		"the recovery record is a revocation now")
	assert.Equal(t, 1, route.revokeInitiatedEvents(), "the owner sees the revoke under way")

	route.answer(t, opID, mioty.CmdDLDataRevokeResponse, map[string]interface{}{})

	route.assertRevokedNotMoved(t)
	assert.Equal(t, opID, lastOpID(t, route.holderTx, mioty.CmdDLDataRevokeComplete))
}

// BSSCI §5.17: a holder that refuses the converted relocation as not holding
// the downlink ends it revoked, as an owner's dlDataRev refused so would.
func TestOwnerRevokeDuringRelocationRefusedAsNotHeldRevokesTheDownlink(t *testing.T) {
	route := newRevocableRoute(t)
	opID := route.heardElsewhere(t)
	route.ownerRevokes(t)

	route.answer(t, opID, mioty.CmdError, map[string]interface{}{"code": int64(bssci.POSIX_ENOENT), "message": "not held"})

	route.assertRevokedNotMoved(t)
}

// An owner's dlDataRev in flight is not followed by a relocation dlDataRev
// for the same downlink: the holder's answer to the owner's revoke ends it.
func TestRelocationWaitsForTheOwnersRevokeInFlight(t *testing.T) {
	route := newRevocableRoute(t)
	assert.Equal(t, ulTestBsEui2, route.ownerRevokes(t))
	require.Equal(t, 1, revokeCount(route.holderTx))
	opID := lastOpID(t, route.holderTx, mioty.CmdDLDataRevoke)

	route.serving.station.Store(ulTestBsEui3)
	route.uplink(t, route.hearing, 32, false)
	route.server.WaitBackground()
	assert.Equal(t, 1, revokeCount(route.holderTx), "no relocation of a downlink being revoked")

	route.answer(t, opID, mioty.CmdDLDataRevokeResponse, map[string]interface{}{})
	route.assertRevokedNotMoved(t)
}

// failingReclaim fails the first return to pending of a relocated downlink.
type failingReclaim struct {
	bssci.DownlinkReclaimer
	failed atomic.Bool
}

func (f *failingReclaim) ReclaimRelocated(ctx context.Context, ownerTenantID, queID int64, bsEUI uint64) ([]storage.PendingDownlink, error) {
	if f.failed.CompareAndSwap(false, true) {
		return nil, assert.AnError
	}
	return f.DownlinkReclaimer.ReclaimRelocated(ctx, ownerTenantID, queID, bsEUI)
}

// A downlink its holder gave up but that cannot be returned to pending is not
// lost: the holder's answer is refused, the downlink stays recorded at the
// holder, and the holder's not-held answer to the next relocation returns it
// to pending and on to the hearing station.
func TestRelocationThatCannotRequeueIsRetried(t *testing.T) {
	route := newRevocableRoute(t)
	route.server.SetDownlinkReclaimer(&failingReclaim{DownlinkReclaimer: stationQueueReclaimer(t, route.queue, route.requeues, logger.NewNop())})
	opID := route.heardElsewhere(t)

	route.answer(t, opID, mioty.CmdDLDataRevokeResponse, map[string]interface{}{})

	assert.Equal(t, opID, lastOpID(t, route.holderTx, mioty.CmdError), "the holder's answer is refused")
	assert.Equal(t, 0, framesOf(route.holderTx, mioty.CmdDLDataRevokeComplete), "the relocation is not completed")
	row := route.queue.row(relocatedDownlink)
	assert.Equal(t, mioty.DLQueueStatusQueued, row.status)
	assert.Equal(t, ulTestBsEui2, row.holder)

	route.uplink(t, route.hearing, 33, false)
	route.server.WaitBackground()
	require.Equal(t, 2, revokeCount(route.holderTx), "the next uplink asks the holder again")
	route.answer(t, lastOpID(t, route.holderTx, mioty.CmdDLDataRevoke), mioty.CmdError,
		map[string]interface{}{"code": int64(bssci.POSIX_ENOENT), "message": "not held"})

	assert.Equal(t, []uint64{relocatedDownlink}, sentQueueIDs(t, route.hearTx), "the hearing station is sent the downlink")
	assert.Equal(t, ulTestBsEui3, route.queue.row(relocatedDownlink).holder)
}

// BSSCI §5.13: a dlDataRevRsp names the operation id of a dlDataRev; one that
// names the station's dlDataQue revokes nothing.
func TestRevokeResponseNamingADownlinkQueueRevokesNothing(t *testing.T) {
	route := newRevocableRoute(t)
	queueOpID := lastOpID(t, route.holderTx, mioty.CmdDLDataQueue)

	route.answer(t, queueOpID, mioty.CmdDLDataRevokeResponse, map[string]interface{}{})

	assert.Equal(t, mioty.DLQueueStatusQueued, route.queue.row(relocatedDownlink).status)
	assert.Equal(t, 0, framesOf(route.holderTx, mioty.CmdDLDataRevokeComplete))
}

func framesOf(conn *testutil.TestConn, command string) int {
	conn.Mu.Lock()
	defer conn.Mu.Unlock()
	var count int
	for _, frame := range conn.SentMessages {
		if frame["command"] == command {
			count++
		}
	}
	return count
}

// staleLookup answers the first lookup with the downlink as it was before
// its relocation finished, as a revoke that read it just before sees it.
type staleLookup struct {
	revocableQueue
	before *storage.DownlinkMessage
	used   atomic.Bool
}

func (l *staleLookup) GetDownlinkByRevocation(ctx context.Context, revocation storage.DownlinkRevocation) (*storage.DownlinkMessage, error) {
	if l.used.CompareAndSwap(false, true) {
		return l.before, nil
	}
	return l.revocableQueue.GetDownlinkByRevocation(ctx, revocation)
}

// An owner's revoke that found the downlink at its former holder just before
// the relocation finished follows it to the station holding it now.
func TestOwnerRevokeFollowsADownlinkRelocatedMeanwhile(t *testing.T) {
	route := newRevocableRoute(t)
	queue := revocableQueue{route.queue}
	before, err := queue.GetDownlinkByRevocation(kctestutil.TestContext(), storage.DownlinkRevocation{QueID: int64(relocatedDownlink)})
	require.NoError(t, err)
	opID := route.heardElsewhere(t)
	route.answer(t, opID, mioty.CmdDLDataRevokeResponse, map[string]interface{}{})
	require.Equal(t, ulTestBsEui3, route.queue.row(relocatedDownlink).holder)
	route.server.SetDownlinkQueueStore(&staleLookup{revocableQueue: queue, before: before})

	assert.Equal(t, ulTestBsEui3, route.ownerRevokes(t))

	assert.Equal(t, 1, revokeCount(route.holderTx), "the former holder is not asked")
	assert.Equal(t, 1, revokeCount(route.hearTx), "the station holding the downlink is asked to drop it")
}
