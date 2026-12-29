package bssci

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/testutil"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/mioty"
)

const resumeDisagreementDbSession = int64(7)

func resumeDisagreementFixture(t *testing.T, lastBsOpID, lastScOpID int64, rows ...PersistedOperation) (*Server, *memoryStatusService, *Session, *Session) {
	t.Helper()
	server := newResumeReissueServer(t)
	status := server.statusSvc.(*memoryStatusService)
	status.persistRows(resumeDisagreementDbSession, rows...)
	previous := &Session{ProtocolSessionState: ProtocolSessionState{
		ID: "previous", DbSessionID: resumeDisagreementDbSession, BaseStationEUI: TestBsEui01,
		SessionUUID: []byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16}, LastBsOpId: lastBsOpID, LastScOpId: lastScOpID,
	}}
	connecting := &Session{ProtocolSessionState: ProtocolSessionState{ID: "connecting", BaseStationEUI: TestBsEui01}}
	return server, status, previous, connecting
}

func statusRow(opID int64) PersistedOperation {
	return PersistedOperation{OperationID: opID, OperationType: mioty.CmdStatus,
		OperationData: []byte(fmt.Sprintf(`{"command":"status","opId":%d}`, opID))}
}

// BSSCI §3, §5.2: operations the session records as open that its own
// counters never issued mean the station and server disagree about what is
// open; a new session starts, the old one is retired with its records.
func TestResumeStartsANewSessionWhenAServiceCenterOperationIsPastItsCounter(t *testing.T) {
	server, status, previous, connecting := resumeDisagreementFixture(t, 3, -2, statusRow(-5))

	require.Nil(t, server.offerResume(testutil.TestContext(), connecting, previous))

	assert.False(t, connecting.IsResumed, "the session is not resumed")
	assert.Nil(t, connecting.resume)
	assert.NotEqual(t, previous.SessionUUID, connecting.SessionUUID, "a new session identity is issued")
	assert.Zero(t, connecting.LastScOpId)
	assert.Equal(t, []int64{resumeDisagreementDbSession}, status.deletedSessions, "the old session's records are removed")
}

// The station counter is written after the operation, so a stored station operation past it is a crash
// in between and not a disagreement: the session resumes with the counter raised.
func TestResumeRaisesTheStationCounterToAStoredStationOperation(t *testing.T) {
	server, status, previous, connecting := resumeDisagreementFixture(t, 3, -2, statusRow(9))

	require.Nil(t, server.offerResume(testutil.TestContext(), connecting, previous))

	assert.True(t, connecting.IsResumed)
	assert.Equal(t, int64(9), connecting.LastBsOpId)
	assert.Empty(t, status.deletedSessions, "nothing is retired")
}

// Open operations within the counters are the normal resume: they are reissued with their original numbers.
func TestResumeKeepsTheSessionWhenOpenOperationsAgreeWithTheCounters(t *testing.T) {
	server, status, previous, connecting := resumeDisagreementFixture(t, 3, -2, statusRow(-2), statusRow(-1), statusRow(3))

	require.Nil(t, server.offerResume(testutil.TestContext(), connecting, previous))

	assert.True(t, connecting.IsResumed)
	require.NotNil(t, connecting.resume)
	assert.Equal(t, previous.SessionUUID, connecting.SessionUUID)
	assert.Equal(t, int64(-2), connecting.LastScOpId)
	assert.Empty(t, status.deletedSessions)
}
