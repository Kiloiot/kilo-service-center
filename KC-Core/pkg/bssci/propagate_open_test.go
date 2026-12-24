package bssci

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/testutil"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/mioty"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

func propagateRow(t *testing.T, opID int64, command string, endpoint PropagatedEndpoint) PersistedOperation {
	t.Helper()
	metadata, err := json.Marshal(propagateRecordMetadata(endpoint))
	require.NoError(t, err)
	return PersistedOperation{
		OperationID: opID, OperationType: command, OperationData: []byte(fmt.Sprintf(`{"command":%q,"opId":%d}`, command, opID)),
		Metadata: metadata,
	}
}

// The propagates in flight on a session are read back with the decision, setup and session they were sent for;
// other operations of the session are not propagates.
func TestOpenPropagationsReadsTheDecisionsInFlight(t *testing.T) {
	server := newResumeReissueServer(t)
	decided := time.Date(2027, time.March, 1, 9, 0, 0, 0, time.UTC)
	attached := PropagatedEndpoint{EUI: 7, TenantID: 3, ID: 11, DecidedAt: &decided, SetupNumber: 2, SessionNumber: 5}
	detached := PropagatedEndpoint{EUI: 8, TenantID: 3, ID: 12, DecidedAt: &decided, SetupNumber: 1, SessionNumber: 0}
	session := newResumeSession(&countingConn{}, nil)
	session.DbSessionID = 41
	server.RegisterSession(session)
	server.statusSvc.(*memoryStatusService).persistRows(41,
		propagateRow(t, -1, mioty.CmdAttachPropagate, attached),
		propagateRow(t, -2, mioty.CmdDetachPropagate, detached),
		statusRow(-3))

	open, err := server.OpenPropagations(testutil.TestContext(), session.ID)

	require.NoError(t, err)
	assert.Equal(t, []OpenPropagation{
		{Decision: models.DecisionAttached, EUI: 7, EndpointID: 11, DecidedAt: &decided, SetupNumber: 2, SessionNumber: 5},
		{Decision: models.DecisionDetached, EUI: 8, EndpointID: 12, DecidedAt: &decided, SetupNumber: 1},
	}, open)
	endpoint := &models.EndPoint{ID: 11, AttachmentChangedAt: &decided, SetupNumber: 2, SessionNumber: 5}
	assert.True(t, open[0].Carries(models.DecisionAttached, endpoint))
	endpoint.SetupNumber = 3
	assert.False(t, open[0].Carries(models.DecisionAttached, endpoint), "a propagate of an earlier setup does not carry the endpoint's decision")
}
