package bssci_test

import (
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	bssci "github.com/Kiloiot/kilo-service-center/KC-Core/pkg/bssci"
	endpointstate "github.com/Kiloiot/kilo-service-center/KC-Core/pkg/endpoint"
	pkgtestutil "github.com/Kiloiot/kilo-service-center/KC-Core/pkg/testutil"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/mioty"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

// storedSession gives the connected station a session row of its own, as a connect does.
func (r decisionRoute) storedSession(t *testing.T, connectionID string) int64 {
	t.Helper()
	ctx := pkgtestutil.TestContext()
	var stationID int64
	require.NoError(t, r.db.QueryRow(ctx, `
		INSERT INTO basestations (bs_eui, name, tenant_id, is_online, connection_type, service_center_url, created_at, updated_at)
		VALUES ($1, $2, $3, false, 'bssci', 'tls://localhost:5000', NOW(), NOW())
		ON CONFLICT (bs_eui) DO UPDATE SET name = EXCLUDED.name RETURNING id`,
		[]byte{0x70, 0xB3, 0xD5, 0x9C, 0xD0, 0x00, 0x09, 0xF1}, "confirmation-station", decisionOtherTenant).Scan(&stationID))
	request := &models.BaseStationSessionCreateRequest{
		BaseStationID: stationID, TenantID: decisionOtherTenant, ConnectionId: &connectionID, CanResume: true,
		Encoding: mioty.EncodingMessagePack,
	}
	id := uuid.New()
	copy(request.SnBsUuid[:], id[:])
	copy(request.SnScUuid[:], id[:])
	created, err := r.repos.BaseStationSessions.CreateSession(ctx, request)
	require.NoError(t, err)
	return created.ID
}

func (r decisionRoute) confirmed(t *testing.T, sessionID int64) []models.StationAttachment {
	t.Helper()
	held, err := r.repos.Endpoints.StationAttachmentsOf(pkgtestutil.TestContext(), sessionID, []int64{r.endpoint.ID})
	require.NoError(t, err)
	return held
}

func (r decisionRoute) propagateAttach(t *testing.T, endpoint *models.EndPoint) int64 {
	t.Helper()
	require.NoError(t, r.server.SendAttachPropagateBySessionID(pkgtestutil.TestContext(), r.session.ID, endpoint))
	return lastOpID(t, r.conn, mioty.CmdAttachPropagate)
}

func (r decisionRoute) answerAttach(t *testing.T, opID int64) {
	t.Helper()
	response := map[string]interface{}{"command": mioty.CmdAttachPropagateResponse, "opId": opID}
	require.NoError(t, r.server.CallHandleAttachPropagateResponse(r.session,
		&bssci.Message{Command: mioty.CmdAttachPropagateResponse, OpId: opID, Data: response}, response))
}

// A station is counted as holding an endpoint only after its answer, never when the attPrp is sent.
func TestStationHoldsAnEndpointOnlyAfterItAnswered(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping integration test in short mode")
	}
	r := newDecisionRoute(t)
	r.session.DbSessionID = r.storedSession(t, "confirm-after-answer")
	attached := r.decide(t, decisionOwnerTenant, r.endpoint.ID, endpointstate.EndpointStatusAttached)

	opID := r.propagateAttach(t, attached)
	assert.Empty(t, r.confirmed(t, r.session.DbSessionID), "the attPrp is on its way, nothing is confirmed")

	r.answerAttach(t, opID)
	held := r.confirmed(t, r.session.DbSessionID)
	require.Len(t, held, 1)
	assert.True(t, held[0].Holds(attached), "the answer confirms the decision it carried")
}

// An answer for a decision that changed while it was on its way confirms nothing; the newer decision is still sent.
func TestAnswerForAnOutdatedDecisionConfirmsNothing(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping integration test in short mode")
	}
	r := newDecisionRoute(t)
	r.session.DbSessionID = r.storedSession(t, "confirm-outdated")
	first := r.decide(t, decisionOwnerTenant, r.endpoint.ID, endpointstate.EndpointStatusAttached)
	opID := r.propagateAttach(t, first)

	r.decide(t, decisionOwnerTenant, r.endpoint.ID, endpointstate.EndpointStatusDetached)
	current := r.decide(t, decisionOwnerTenant, r.endpoint.ID, endpointstate.EndpointStatusAttached)
	r.answerAttach(t, opID)

	assert.Empty(t, r.confirmed(t, r.session.DbSessionID), "the answer is for the outdated attachment")
	require.NoError(t, r.server.SendAttachPropagateBySessionID(pkgtestutil.TestContext(), r.session.ID, current))
	assert.Equal(t, 2, r.sent(mioty.CmdAttachPropagate), "the newer decision is still sent")
}

// An old connection's late answer is recorded on its own session only: the station's current session still lacks the endpoint.
func TestLateAnswerOfAnOldConnectionConfirmsNothingForTheCurrentSession(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping integration test in short mode")
	}
	r := newDecisionRoute(t)
	oldSession := r.storedSession(t, "confirm-old-connection")
	_, err := r.db.Exec(pkgtestutil.TestContext(), `UPDATE basestation_sessions SET status = $2, ended_at = NOW() WHERE id = $1`,
		oldSession, models.SessionStatusDisconnected)
	require.NoError(t, err)
	currentSession := r.storedSession(t, "confirm-current-connection")
	r.session.DbSessionID = oldSession
	attached := r.decide(t, decisionOwnerTenant, r.endpoint.ID, endpointstate.EndpointStatusAttached)
	opID := r.propagateAttach(t, attached)

	r.answerAttach(t, opID)

	assert.NotEmpty(t, r.confirmed(t, oldSession))
	assert.Empty(t, r.confirmed(t, currentSession), "the current connection did not answer")
}
