package bssci

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/testutil"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/mioty"
)

// endingSessions records the sessions terminated and dropped from the resume index.
type endingSessions struct {
	SessionService
	terminated []string
	removed    []string
}

func (e *endingSessions) TerminateSession(ctx context.Context, session *Session) error {
	e.terminated = append(e.terminated, session.ID)
	return e.SessionService.TerminateSession(ctx, session)
}

func (e *endingSessions) RemoveSession(session *Session) {
	e.removed = append(e.removed, session.ID)
	e.SessionService.RemoveSession(session)
}

// A change of a station's network approval ends its live session, so the
// reach it was admitted with ends too: the session leaves the live map and
// the resume index, its connection is closed, and nothing is left to end.
func TestEndSessionsForApproval_EndsTheLiveSession(t *testing.T) {
	server := newResumeReissueServer(t)
	server.config.StatusRequestInitialDelay = time.Hour
	conn := &countingConn{}
	live := newActivationSession("approved-session", conn)
	t.Cleanup(func() { stopSessionStatus(live) })
	require.NoError(t, server.handleConnectComplete(live, &Message{Command: mioty.CmdConnectComplete}, nil))
	require.NotNil(t, server.GetSessionByEUI(TestBsEui01))
	ending := &endingSessions{SessionService: server.sessionSvc}
	server.sessionSvc = ending

	assert.True(t, server.EndSessionsForApproval(testutil.TestContext(), TestBsEui01))

	assert.Nil(t, server.GetSessionByEUI(TestBsEui01), "the session is no longer live")
	assert.Equal(t, []string{live.ID}, ending.terminated, "the session record is terminated, so it is never resumed")
	assert.Equal(t, []string{live.ID}, ending.removed, "and it leaves the resume index")
	assert.Positive(t, conn.closes, "the station is disconnected and reconnects")
	assert.False(t, server.EndSessionsForApproval(testutil.TestContext(), TestBsEui01), "nothing left to end")
}

// A connect that read the station's approval before it changed never goes
// live: it is refused at conCmp, while a connect admitted under the new
// approval goes live as usual.
func TestConnectAdmittedBeforeAnApprovalChangeIsRefused(t *testing.T) {
	server := newResumeReissueServer(t)
	server.config.StatusRequestInitialDelay = time.Hour
	stale := newActivationSession("admitted-before-the-change", &countingConn{})
	t.Cleanup(func() { stopSessionStatus(stale) })
	stale.approvalEpoch = server.sessions.approvalEpoch(TestBsEui01)

	server.EndSessionsForApproval(testutil.TestContext(), TestBsEui01)

	err := server.handleConnectComplete(stale, &Message{Command: mioty.CmdConnectComplete}, nil)
	require.ErrorIs(t, err, ErrStationApprovalChanged)
	assert.Nil(t, server.GetSessionByEUI(TestBsEui01), "the refused connect is not live")

	fresh := newActivationSession("admitted-after-the-change", &countingConn{})
	t.Cleanup(func() { stopSessionStatus(fresh) })
	fresh.approvalEpoch = server.sessions.approvalEpoch(TestBsEui01)
	require.NoError(t, server.handleConnectComplete(fresh, &Message{Command: mioty.CmdConnectComplete}, nil))
	live, ok := server.GetSessionByEUI(TestBsEui01).(*Session)
	require.True(t, ok)
	assert.Equal(t, fresh.ID, live.ID)
}

// The approval epoch is per station: another station's change leaves a
// connect alone.
func TestApprovalChangeOfAnotherStationLeavesTheConnectAlone(t *testing.T) {
	server := newResumeReissueServer(t)
	server.config.StatusRequestInitialDelay = time.Hour
	session := newActivationSession("other-station-changed", &countingConn{})
	t.Cleanup(func() { stopSessionStatus(session) })

	server.EndSessionsForApproval(testutil.TestContext(), TestBsEui02)

	require.NoError(t, server.handleConnectComplete(session, &Message{Command: mioty.CmdConnectComplete}, nil))
	assert.NotNil(t, server.GetSessionByEUI(TestBsEui01))
}
