package bssci_test

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	services "github.com/Kiloiot/kilo-service-center/KC-Core/internal/services/bssci"
	bssci "github.com/Kiloiot/kilo-service-center/KC-Core/pkg/bssci"
	endpointstate "github.com/Kiloiot/kilo-service-center/KC-Core/pkg/endpoint"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/logger"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/propagation"
	pkgtestutil "github.com/Kiloiot/kilo-service-center/KC-Core/pkg/testutil"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/mioty"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

var errReclaimFailed = errors.New("the queue could not be reclaimed")

// syncOnce runs one synchronization of the connected station against the real endpoint table.
func (r decisionRoute) syncOnce(t *testing.T) {
	t.Helper()
	svc := services.NewPropagationService(r.repos.Endpoints, r.repos.Endpoints, r.server,
		services.NewStationReach(models.NetworkKeyAllStations), logger.NewNop())
	station := propagation.BaseStationSession{ID: r.session.ID, DatabaseSessionID: r.session.DbSessionID,
		TenantID: decisionOtherTenant, Resumed: true}
	require.NoError(t, svc.ReconcileBaseStation(pkgtestutil.TestContext(), station, nil))
}

// A resumed station is reissued the stored attPrp only while it still stands: one whose endpoint was detached,
// removed or re-attached while the station was away is replaced by an error, and the station is then detached
// or sent the current attachment, so it does not keep the old key.
func TestStoredAttachPropagateThatNoLongerStandsIsNotSentAgain(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping integration test in short mode")
	}
	cases := map[string]struct {
		change     func(t *testing.T, r decisionRoute)
		wantAttach int
		wantDetach int
	}{
		"detached while away": {change: func(t *testing.T, r decisionRoute) {
			r.decide(t, decisionOwnerTenant, r.endpoint.ID, endpointstate.EndpointStatusDetached)
		}, wantAttach: 1, wantDetach: 1},
		"removed while away": {change: func(t *testing.T, r decisionRoute) {
			_, err := r.db.Exec(pkgtestutil.TestContext(), `DELETE FROM endpoints WHERE id = $1`, r.endpoint.ID)
			require.NoError(t, err)
		}, wantAttach: 1, wantDetach: 1},
		"re-keyed while away": {change: func(t *testing.T, r decisionRoute) {
			_, err := r.db.Exec(pkgtestutil.TestContext(), `UPDATE endpoints SET setup_number = setup_number + 1 WHERE id = $1`, r.endpoint.ID)
			require.NoError(t, err)
			r.decide(t, decisionOwnerTenant, r.endpoint.ID, endpointstate.EndpointStatusDetached)
			r.decide(t, decisionOwnerTenant, r.endpoint.ID, endpointstate.EndpointStatusAttached)
		}, wantAttach: 2, wantDetach: 0},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			r := newDecisionRoute(t)
			r.session.DbSessionID = r.storedSession(t, "reissue-"+name)
			attached := r.decide(t, decisionOwnerTenant, r.endpoint.ID, endpointstate.EndpointStatusAttached)
			opID := r.propagateAttach(t, attached)
			require.Equal(t, 1, r.sent(mioty.CmdAttachPropagate))

			tc.change(t, r)
			require.NoError(t, r.server.CallReissueStoredOperation(r.session, opID))
			assert.Equal(t, 1, r.sent(mioty.CmdAttachPropagate), "the old key is not sent again")
			assert.Equal(t, 1, r.sent(mioty.CmdError), "the open operation is ended by an error")

			r.syncOnce(t)
			assert.Equal(t, tc.wantAttach, r.sent(mioty.CmdAttachPropagate))
			assert.Equal(t, tc.wantDetach, r.sent(mioty.CmdDetachPropagate), "the station does not keep the old key")
		})
	}
}

// A stored attPrp that still stands is sent again as it was.
func TestStoredAttachPropagateThatStillStandsIsSentAgain(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping integration test in short mode")
	}
	r := newDecisionRoute(t)
	r.session.DbSessionID = r.storedSession(t, "reissue-standing")
	attached := r.decide(t, decisionOwnerTenant, r.endpoint.ID, endpointstate.EndpointStatusAttached)
	opID := r.propagateAttach(t, attached)

	require.NoError(t, r.server.CallReissueStoredOperation(r.session, opID))

	assert.Equal(t, 2, r.sent(mioty.CmdAttachPropagate))
	assert.Zero(t, r.sent(mioty.CmdError))
}

// The endpoint is detached between the send and the answer: the station took a key it must not hold, so a detach follows.
func TestAttachAnsweredAfterTheEndpointWasDetachedIsFollowedByADetach(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping integration test in short mode")
	}
	r := newDecisionRoute(t)
	r.session.DbSessionID = r.storedSession(t, "answer-after-detach")
	attached := r.decide(t, decisionOwnerTenant, r.endpoint.ID, endpointstate.EndpointStatusAttached)
	opID := r.propagateAttach(t, attached)
	r.decide(t, decisionOwnerTenant, r.endpoint.ID, endpointstate.EndpointStatusDetached)

	r.answerAttach(t, opID)
	r.syncOnce(t)

	assert.Equal(t, 1, r.sent(mioty.CmdDetachPropagate))
}

// A confirmation whose follow-up failed is worked again: the endpoint is not counted as held until the held
// downlinks were returned and the decision was recorded.
func TestAttachWhoseQueueReclaimFailedIsNotConfirmedAndIsSentAgain(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping integration test in short mode")
	}
	r := newDecisionRoute(t)
	r.session.DbSessionID = r.storedSession(t, "reclaim-fails")
	reclaims := &bssci.EndpointQueueReclaims{Err: errReclaimFailed}
	r.server.SetDownlinkReclaimer(reclaims)
	attached := r.decide(t, decisionOwnerTenant, r.endpoint.ID, endpointstate.EndpointStatusAttached)
	opID := r.propagateAttach(t, attached)

	r.answerAttach(t, opID)
	assert.Empty(t, r.confirmed(t, r.session.DbSessionID), "the follow-up did not finish, so the endpoint is not confirmed")

	reclaims.Err = nil
	r.syncOnce(t)
	assert.Equal(t, 2, r.sent(mioty.CmdAttachPropagate), "the attachment is sent again")
	r.answerAttach(t, lastOpID(t, r.conn, mioty.CmdAttachPropagate))
	assert.Len(t, r.confirmed(t, r.session.DbSessionID), 1)
	assert.Equal(t, 2, reclaims.Count)
}
