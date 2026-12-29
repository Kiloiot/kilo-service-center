package bssci

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/mioty"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

const (
	gateTenant   = int64(7)
	gateQueueID  = int64(4321)
	gateEndpoint = uint64(0x70B3D5677011151F)
	gateOpID     = int64(-3)
	gateSession  = int64(15)
)

// gateStore answers whether a stored dlDataQue stands and notes the operations it was asked about.
type gateStore struct {
	stands bool
	err    error
	asked  []models.ResumedDownlink
}

func (g *gateStore) StandsOnResume(_ context.Context, stored models.ResumedDownlink, _ time.Time) (bool, error) {
	g.asked = append(g.asked, stored)
	return g.stands, g.err
}

// storedDownlinkQueue is a dlDataQue as a resume finds it stored.
func storedDownlinkQueue() *PendingOperation {
	req := dlDataQueueRequest{epEui: gateEndpoint, queId: gateQueueID, payloads: [][]byte{{1, 2, 3}}, prio: 1, tenantID: gateTenant}
	return &PendingOperation{
		OperationID: gateOpID, OperationType: mioty.CmdDLDataQueue,
		Message: dlDataQueueMessage(gateOpID, req), Metadata: dlDataQueueMetadata(TestBsEui01, req),
	}
}

// gateSessionOn is a stored session of the server that resumes with one dlDataQue.
func gateSessionOn(t *testing.T, server *Server) (*Session, *countingConn) {
	t.Helper()
	conn := &countingConn{}
	session := newResumeSession(conn, []*PendingOperation{storedDownlinkQueue()})
	session.DbSessionID = gateSession
	session.Encoding = EncodingJSON
	t.Cleanup(func() { stopSessionStatus(session) })
	server.sessions.add(session)
	return session, conn
}

// resumeWith resumes a session that stored one dlDataQue and returns the commands the station was sent.
func resumeWith(t *testing.T, store ResumedDownlinkStore) []string {
	t.Helper()
	server := newResumeReissueServer(t)
	server.resumedDownlinks = store
	session, conn := gateSessionOn(t, server)

	require.NoError(t, server.handleConnectComplete(session, &Message{OpId: 0, Command: mioty.CmdConnectComplete}, nil))
	return conn.writtenCommands(t)
}

func TestResume_ADownlinkThatStillStandsIsWrittenAgainAsStored(t *testing.T) {
	store := &gateStore{stands: true}

	commands := resumeWith(t, store)

	require.Len(t, store.asked, 1)
	assert.Equal(t, []int64{gateTenant, gateQueueID, gateOpID, gateSession},
		[]int64{store.asked[0].TenantID, store.asked[0].QueID, store.asked[0].OperationID, store.asked[0].StationSessionID})
	assert.Contains(t, commands, mioty.CmdDLDataQueue)
	assert.NotContains(t, commands, mioty.CmdDLDataRevoke)
}

func TestResume_ADownlinkThatNoLongerStandsIsNotWrittenAndIsAskedBack(t *testing.T) {
	commands := resumeWith(t, &gateStore{stands: false})

	assert.NotContains(t, commands, mioty.CmdDLDataQueue, "nothing is written for a command that no longer stands")
	assert.Contains(t, commands, mioty.CmdError, "the stored operation ends on both sides")
	assert.Contains(t, commands, mioty.CmdDLDataRevoke, "the station may hold it, so it is asked to give it up")
}

func TestResume_ADownlinkOfAnEndpointOnThePreviousRulesIsWrittenAsBefore(t *testing.T) {
	commands := resumeWith(t, everythingStands{})

	assert.Contains(t, commands, mioty.CmdDLDataQueue)
}

func TestResume_AFailedCheckStopsTheResume(t *testing.T) {
	server := newResumeReissueServer(t)
	server.resumedDownlinks = &gateStore{err: errors.New("database down")}
	session, conn := gateSessionOn(t, server)

	err := server.handleConnectComplete(session, &Message{OpId: 0, Command: mioty.CmdConnectComplete}, nil)

	require.Error(t, err)
	assert.NotContains(t, conn.writtenCommands(t), mioty.CmdDLDataQueue)
}
