package bssci_test

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	bssciservices "github.com/Kiloiot/kilo-service-center/KC-Core/internal/services/bssci"
	bssci "github.com/Kiloiot/kilo-service-center/KC-Core/pkg/bssci"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/bssci/testutil"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/logger"
	pkgtestutil "github.com/Kiloiot/kilo-service-center/KC-Core/pkg/testutil"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/mioty"
	"github.com/Kiloiot/kilo-service-center/pkg/clock"
)

// relocatedDownlink is the downlink queued at the first station that heard
// the endpoint.
const relocatedDownlink uint64 = 7_300_000_000_000_301

// switchableServing names the station serving every endpoint; a test moves it
// as the endpoint is heard elsewhere.
type switchableServing struct{ station atomic.Uint64 }

func (s *switchableServing) ServingStation(context.Context, int64, uint64) (uint64, bool, error) {
	station := s.station.Load()
	return station, station != 0, nil
}

// relocationRoute is a downlink queued at the station that first heard the
// endpoint, with a second station of the owner about to hear it.
type relocationRoute struct {
	server   *bssci.Server
	queue    *stationQueue
	requeues *requeueLog
	serving  *switchableServing
	holder   *bssci.Session
	holderTx *testutil.TestConn
	hearing  *bssci.Session
	hearTx   *testutil.TestConn
	events   *ulCapturingEventStore
}

func newRelocationRoute(t *testing.T) relocationRoute {
	t.Helper()
	server, events := setupULTestServer(t, newULFakeUplinkStore(), registeredEndpoint(ulTestTenantID))
	queue := newStationQueue(relocatedDownlink)
	dispatcher, err := bssciservices.NewDownlinkDispatcher(logger.NewNop(), queue, queue,
		&ulWindowClaims{claimed: map[ulWindowKey]bool{}}, server.SendDLDataQueue, clock.SystemClock{})
	require.NoError(t, err)
	requeues := &requeueLog{}
	reclaimer, err := bssciservices.NewDownlinkReclaimer(bssciservices.DownlinkReclaimerDeps{
		Store: queue, Revocations: noRevocations{}, Removed: noRevocations{}, Events: requeues,
		Expiries: noRevocations{}, Tenants: noRevocations{}, Logger: logger.NewNop(),
	})
	require.NoError(t, err)
	serving := &switchableServing{}
	server.SetDownlinkDispatcher(dispatcher)
	server.SetDownlinkReclaimer(reclaimer)
	server.SetPendingDownlinks(queue)
	server.SetServingStations(serving)
	holder, holderTx := openStation(server, ulTestBsEui2, "holding-station", true)
	hearing, hearTx := openStation(server, ulTestBsEui3, "hearing-station", true)
	route := relocationRoute{server: server, queue: queue, requeues: requeues, serving: serving,
		holder: holder, holderTx: holderTx, hearing: hearing, hearTx: hearTx, events: events}

	serving.station.Store(ulTestBsEui2)
	route.uplink(t, holder, 31, true)
	server.WaitBackground()
	require.Equal(t, []uint64{relocatedDownlink}, sentQueueIDs(t, holderTx))
	require.Equal(t, mioty.DLQueueStatusQueued, queue.row(relocatedDownlink).status)
	return route
}

// uplink delivers one telegram of the endpoint to the station.
func (r relocationRoute) uplink(t *testing.T, session *bssci.Session, packetCnt int64, dlOpen bool) {
	t.Helper()
	data := buildTestULDataPayload(ulTestEpEui, packetCnt, time.Now().UnixNano(), 15.5, -80.0, []byte{byte(packetCnt)})
	data["dlOpen"] = dlOpen
	require.NoError(t, r.server.CallHandleULData(session, buildTestMessage(packetCnt, data), data))
}

// heardElsewhere moves the endpoint to the hearing station and waits for the
// relocation dlDataRev its uplink starts at the holder.
func (r relocationRoute) heardElsewhere(t *testing.T) int64 {
	t.Helper()
	r.serving.station.Store(ulTestBsEui3)
	r.uplink(t, r.hearing, 32, false)
	r.server.WaitBackground()
	require.Equal(t, 1, revokeCount(r.holderTx), "the holder is asked to give the downlink up")
	return lastOpID(t, r.holderTx, mioty.CmdDLDataRevoke)
}

// answer delivers the holder's answer to the relocation dlDataRev.
func (r relocationRoute) answer(t *testing.T, opID int64, command string, data map[string]interface{}) {
	t.Helper()
	data["command"], data["opId"] = command, opID
	require.NoError(t, r.server.CallHandleMessage(r.holder, &bssci.Message{Command: command, OpId: opID, Data: data}, data))
}

func revokeCount(conn *testutil.TestConn) int {
	conn.Mu.Lock()
	defer conn.Mu.Unlock()
	var count int
	for _, frame := range conn.SentMessages {
		if frame["command"] == mioty.CmdDLDataRevoke {
			count++
		}
	}
	return count
}

// BSSCI §5.13, radio §3.6.1: only a station that hears the endpoint can use
// its downlink window. A downlink queued at the station that heard it first
// is given up there by dlDataRev once another station of the owner hears the
// endpoint, returns to pending and is sent through the hearing station; it is
// moved, not revoked, so the owner sees no revocation.
func TestHeldDownlinkIsDeliveredThroughTheHearingStation(t *testing.T) {
	route := newRelocationRoute(t)

	opID := route.heardElsewhere(t)
	route.answer(t, opID, mioty.CmdDLDataRevokeResponse, map[string]interface{}{})

	assert.Equal(t, []uint64{relocatedDownlink}, sentQueueIDs(t, route.hearTx), "the hearing station is sent the downlink")
	row := route.queue.row(relocatedDownlink)
	assert.Equal(t, mioty.DLQueueStatusQueued, row.status)
	assert.Equal(t, ulTestBsEui3, row.holder)
	assert.Equal(t, []uint64{relocatedDownlink}, route.requeues.queueIDs(), "the return to the queue is announced")
	assert.Equal(t, opID, lastOpID(t, route.holderTx, mioty.CmdDLDataRevokeComplete), "the holder's revoke is completed")
	for _, event := range route.events.CapturedEvents() {
		assert.NotContains(t, event.EventType, "revok", "a relocated downlink is not reported revoked")
	}

	route.uplink(t, route.hearing, 33, false)
	route.server.WaitBackground()
	assert.Equal(t, 1, revokeCount(route.holderTx), "a downlink already at the serving station is not moved again")
}

// BSSCI §5.17: a holder that answers the relocation dlDataRev with an error
// that does not say it no longer holds the downlink may already have sent
// it, so it stays where it is for its dlDataRes to settle; a later uplink may
// try again.
func TestRefusedRelocationLeavesTheDownlinkAtItsHolder(t *testing.T) {
	route := newRelocationRoute(t)
	route.server.SetRevokeNotHeldCodes([]int{bssci.POSIX_ENOENT})

	opID := route.heardElsewhere(t)
	route.answer(t, opID, mioty.CmdError, map[string]interface{}{"code": int64(bssci.POSIX_EAGAIN), "message": "busy"})

	row := route.queue.row(relocatedDownlink)
	assert.Equal(t, mioty.DLQueueStatusQueued, row.status)
	assert.Equal(t, ulTestBsEui2, row.holder)
	assert.Empty(t, sentQueueIDs(t, route.hearTx))
	assert.Empty(t, route.requeues.queueIDs())

	route.uplink(t, route.hearing, 33, false)
	route.server.WaitBackground()
	assert.Equal(t, 2, revokeCount(route.holderTx), "the next uplink asks the holder again")
}

// One relocation per downlink is in flight: the hearing station's next
// uplink before the holder answers sends no second dlDataRev.
func TestRelocationInFlightIsNotRepeated(t *testing.T) {
	route := newRelocationRoute(t)

	route.heardElsewhere(t)
	route.uplink(t, route.hearing, 33, false)
	route.server.WaitBackground()

	assert.Equal(t, 1, revokeCount(route.holderTx))
}

// noRevocations holds no revocation and no removed station's downlinks.
type noRevocations struct{}

func (noRevocations) ExpireStationRevocations(context.Context, uint64) ([]*storage.DownlinkMessage, error) {
	return nil, nil
}

func (noRevocations) ExpireRemovedStationDownlinks(context.Context, uint64) ([]*storage.DownlinkMessage, error) {
	return nil, nil
}

func (noRevocations) ReportExpiredAtStation(context.Context, *storage.DownlinkMessage) {}

func (noRevocations) UnregisterQueueTenant(int64) {}

// takeBack asks the stations holding commands of the endpoint to give them up, as the start of draining does.
func (r relocationRoute) takeBack() {
	r.server.TakeBackHeldCommands(pkgtestutil.TestContext(), ulTestTenantID, ulTestEpEui)
	r.server.WaitBackground()
}

// A command taken back at the station that holds it waits again; its sender is not told it was revoked.
func TestCommandTakenBackAtItsHolderWaitsAgainAndIsNotReportedRevoked(t *testing.T) {
	route := newRelocationRoute(t)
	route.serving.station.Store(0)

	route.takeBack()
	require.Equal(t, 1, revokeCount(route.holderTx), "the holder is asked to give the command up")
	route.answer(t, lastOpID(t, route.holderTx, mioty.CmdDLDataRevoke), mioty.CmdDLDataRevokeResponse, map[string]interface{}{})

	row := route.queue.row(relocatedDownlink)
	assert.Equal(t, mioty.DLQueueStatusPending, row.status)
	assert.Equal(t, []uint64{relocatedDownlink}, route.requeues.queueIDs())
	for _, event := range route.events.CapturedEvents() {
		assert.NotContains(t, event.EventType, "revok", "a command taken back is not reported revoked")
	}
}

// A second start of draining while the first request is open sends no second request.
func TestTakingCommandsBackTwiceSendsOneRequest(t *testing.T) {
	route := newRelocationRoute(t)
	route.serving.station.Store(0)

	route.takeBack()
	route.takeBack()

	assert.Equal(t, 1, revokeCount(route.holderTx))
}

// A holder that is not connected keeps its command and nothing is sent to anyone.
func TestCommandAtAnOfflineHolderStaysThere(t *testing.T) {
	route := newRelocationRoute(t)
	route.serving.station.Store(0)
	route.holder.HandshakeComplete = false

	route.takeBack()

	assert.Zero(t, revokeCount(route.holderTx))
	assert.Equal(t, mioty.DLQueueStatusQueued, route.queue.row(relocatedDownlink).status)
}

// A station that already sent the command answers that it holds nothing, and the command is settled by its result.
func TestCommandTheStationAlreadySentIsNotTakenBack(t *testing.T) {
	route := newRelocationRoute(t)
	route.serving.station.Store(0)
	route.server.SetRevokeNotHeldCodes([]int{bssci.POSIX_ENOENT})

	route.takeBack()
	route.answer(t, lastOpID(t, route.holderTx, mioty.CmdDLDataRevoke), mioty.CmdError, map[string]interface{}{"code": int64(bssci.POSIX_EAGAIN), "message": "sent"})

	row := route.queue.row(relocatedDownlink)
	assert.Equal(t, mioty.DLQueueStatusQueued, row.status, "an answer that does not say it is not held leaves the command for its result")
	assert.Empty(t, route.requeues.queueIDs())
}
