package bssci

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	bsscitest "github.com/Kiloiot/kilo-service-center/KC-Core/pkg/bssci/testutil"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/mioty"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

const (
	detachOwnerTenant   = int64(1)
	detachForeignTenant = int64(2)
)

// A base station of another tenant relays an endpoint's traffic but cannot
// detach it: the detach signature cannot be checked (radio spec §3.7.1), so a
// det it reports leaves the endpoint attached and is recorded on the endpoint.
func TestDetachThroughAnotherTenantsStationLeavesTheEndpointAttached(t *testing.T) {
	const opID = int64(811)
	env := newDetachTestEnv(t, &Config{
		DetachSignatureValidationEnabled: detachSigValidationOff,
		MessageEncoding:                  EncodingJSON,
	}, buildTestEndpoint(TestEpEui01, detachOwnerTenant))
	env.session.ResolvedTenantID = detachForeignTenant
	env.session.HandshakeComplete = true
	env.server.RegisterSession(env.session)
	ownStation := &bsscitest.TestConn{Encoding: EncodingJSON}
	env.server.RegisterSession(&Session{
		ProtocolSessionState: ProtocolSessionState{
			ID: "detach-owner-station", BaseStationEUI: TestBsEui02, ResolvedTenantID: detachOwnerTenant,
			DbSessionID: 3, Encoding: EncodingJSON, SessionUUID: uuidBytes(), HandshakeComplete: true,
		},
		Conn: ownStation,
	})
	broadcaster := NewMockSCACIEPStatusBroadcaster()
	env.server.SetSCACIEPStatusBroadcaster(broadcaster)

	payload := buildDetachPayload(TestEpEui01)
	require.NoError(t, env.server.handleDetach(env.session, &Message{Command: mioty.CmdDetach, OpId: opID, Data: payload}, payload))
	require.NotNil(t, env.conn.LastMessage(mioty.CmdDetachResponse), "the reporting station is answered as usual")
	require.NoError(t, env.server.handleDetachComplete(env.session, &Message{Command: mioty.CmdDetachComplete, OpId: opID}, map[string]interface{}{}))
	env.server.wg.Wait()

	assert.False(t, ownStation.SeenCommand(mioty.CmdDetachPropagate), "the owner's stations keep the endpoint")
	assert.Zero(t, broadcaster.CallCount(), "no detachment is announced")
	env.repo.mu.Lock()
	assert.Empty(t, env.repo.detachStateCalls, "the endpoint's detach state is not written")
	assert.Empty(t, env.repo.radioMetricsUpdates, "the endpoint's radio metrics are not written")
	env.repo.mu.Unlock()

	refused := env.eventsOfType(models.EventTypeEndpointDetachRefused)
	require.Len(t, refused, 1, "the refused detach is recorded on the endpoint")
	assert.Equal(t, "1", refused[0].TenantID, "under the endpoint owner")
	assert.NotContains(t, string(refused[0].Details), mioty.FormatEUI64(env.session.BaseStationEUI), "the other tenant's station is not named")
	assert.Empty(t, env.eventsOfType(models.EventTypeEndpointDetached), "no detachment is recorded")
}

// The owner's own station still detaches the endpoint over the air.
func TestDetachThroughTheOwnersStationDetachesTheEndpoint(t *testing.T) {
	const opID = int64(812)
	env := newDetachTestEnv(t, &Config{
		DetachSignatureValidationEnabled: detachSigValidationOff,
		MessageEncoding:                  EncodingJSON,
	}, buildTestEndpoint(TestEpEui01, detachOwnerTenant))
	env.session.HandshakeComplete = true
	env.server.RegisterSession(env.session)

	payload := buildDetachPayload(TestEpEui01)
	require.NoError(t, env.server.handleDetach(env.session, &Message{Command: mioty.CmdDetach, OpId: opID, Data: payload}, payload))
	require.NoError(t, env.server.handleDetachComplete(env.session, &Message{Command: mioty.CmdDetachComplete, OpId: opID}, map[string]interface{}{}))
	env.server.wg.Wait()

	env.repo.mu.Lock()
	assert.NotEmpty(t, env.repo.detachStateCalls, "the endpoint's detach state is written")
	env.repo.mu.Unlock()
	assert.Len(t, env.eventsOfType(models.EventTypeEndpointDetached), 1)
	assert.Empty(t, env.eventsOfType(models.EventTypeEndpointDetachRefused))
}

func (env *detachTestEnv) eventsOfType(eventType string) []*models.SystemEvent {
	env.events.mu.Lock()
	defer env.events.mu.Unlock()
	var found []*models.SystemEvent
	for _, event := range env.events.created {
		if event.EventType == eventType {
			found = append(found, event)
		}
	}
	return found
}
