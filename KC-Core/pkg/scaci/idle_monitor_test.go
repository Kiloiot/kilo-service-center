package scaci

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	dbconfig "github.com/Kiloiot/kilo-service-center/KC-DB/common/config"
)

// idleMonitorServer serves one session that has been silent past PingInterval.
func idleMonitorServer(state SessionState) (*Server, *Session, *orderingRecorder, time.Time) {
	conn := &mockConn{}
	recorder := &orderingRecorder{conn: conn}
	server := newDeliveryServer(conn, recorder, &Config{LogPingOperations: true})
	session := server.registry.sessions[conn]
	now := time.Now()
	session.setState(state)
	session.UpdateLastSeen(now.Add(-2 * dbconfig.PingInterval))
	return server, session, recorder, now
}

// A reissuing session's silence counts toward the established read deadline,
// so it is pinged; the ping waits for the reissue and goes out after it.
func TestPingIdleSessions_PingsAReissuingSessionAfterItsReissue(t *testing.T) {
	server, session, recorder, now := idleMonitorServer(StateReissuing)
	session.issueMu.Lock()

	server.pingIdleSessions(now)
	server.pingIdleSessions(now)
	assert.Empty(t, recorder.recordedBeforeWrite(), "no ping goes out before the reissued operations")

	session.issueMu.Unlock()
	server.wg.Wait()
	server.persistTasks.wg.Wait()
	assert.Len(t, recorder.recordedBeforeWrite(), 1, "one keepalive per session at a time")
	assert.False(t, session.pingPending.Load())
}

func TestPingIdleSessions_OneSessionWaitingDoesNotDelayAnother(t *testing.T) {
	server, waiting, recorder, now := idleMonitorServer(StateReissuing)
	activeConn := &mockConn{}
	active := activeBroadcastSession(broadcastULDataTestTenant)
	active.ID = deliveryTestSessionID + 1
	active.UpdateLastSeen(now.Add(-2 * dbconfig.PingInterval))
	server.registry.sessions[activeConn] = active
	waiting.issueMu.Lock()

	server.pingIdleSessions(now)
	require.Eventually(t, func() bool { return len(recorder.recordedBeforeWrite()) == 1 },
		time.Second, time.Millisecond, "the active session is pinged while the other waits for its reissue")
	assert.True(t, waiting.pingPending.Load())

	waiting.issueMu.Unlock()
	server.wg.Wait()
	server.persistTasks.wg.Wait()
	assert.Len(t, recorder.recordedBeforeWrite(), 2)
}

func TestPingIdleSessions_LeavesARecentlyHeardSessionAlone(t *testing.T) {
	server, session, recorder, now := idleMonitorServer(StateActive)
	session.UpdateLastSeen(now)

	server.pingIdleSessions(now)
	server.wg.Wait()
	assert.Empty(t, recorder.recordedBeforeWrite())
}
