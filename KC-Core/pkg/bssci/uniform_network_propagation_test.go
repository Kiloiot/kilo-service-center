package bssci

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	bsscitest "github.com/Kiloiot/kilo-service-center/KC-Core/pkg/bssci/testutil"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/endpoint"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/logger"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/propagation"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/scheduler"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/testutil"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/mioty"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

// Tenants of the uniform radio network tests: the endpoint belongs to its
// owner, the base station that is sent its attachment to another tenant.
const (
	uniformOwnerTenant   = int64(1)
	uniformStationTenant = int64(4)
	uniformEndpointID    = int64(5101)
)

// updateCountingEndpoints counts the endpoint attachment-state updates.
type updateCountingEndpoints struct {
	*fakeEndpointRepo
	mu      sync.Mutex
	updates int
}

func (r *updateCountingEndpoints) EndpointAttachmentStateUpdate(ctx context.Context, tenantID, endpointID int64, p models.EndpointAttachmentStateParams) error {
	r.mu.Lock()
	r.updates++
	r.mu.Unlock()
	return r.fakeEndpointRepo.EndpointAttachmentStateUpdate(ctx, tenantID, endpointID, p)
}

// recordingAttachSessions counts the over-the-air attach sessions stored.
type recordingAttachSessions struct {
	mu        sync.Mutex
	persisted int
}

func (p *recordingAttachSessions) PersistAttachSession(context.Context, AttachSessionRecord) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.persisted++
	return nil
}

type uniformFixture struct {
	server    *Server
	endpoints *updateCountingEndpoints
	sessions  *recordingAttachSessions
	events    *recordingEventStore
}

// uniformDecidedAt is when the propagated attachment was decided.
var uniformDecidedAt = time.Date(2027, time.March, 1, 9, 0, 0, 0, time.UTC)

// newUniformFixture serves an attached endpoint of the owner tenant on a
// server whose default tenant is the station's, so a write that loses the
// owner shows.
func newUniformFixture(t *testing.T, bidi bool) *uniformFixture {
	t.Helper()
	var eui models.EUI
	binary.BigEndian.PutUint64(eui[:], TestEpEui01)
	endpoints := &updateCountingEndpoints{fakeEndpointRepo: newFakeEndpointRepo(&models.EndPoint{
		ID: uniformEndpointID, EUI: eui, TenantID: uniformOwnerTenant, Bidi: bidi, NwkSnKey: testPresharedKey(),
		EpStatus: EndpointStatusAttached,
	})}
	log := logger.NewNop()
	events := &recordingEventStore{}
	sessionSvc, downlinkSvc, statusSvc, connectionSvc, broadcaster, queueSerializer, auditLogger, tenantResolver, _ := CreateTestServices(log, events)
	server := NewTestServer(log, newStubStorage(), events, uniformStationTenant,
		sessionSvc, downlinkSvc, statusSvc, connectionSvc, broadcaster, queueSerializer, auditLogger, tenantResolver)
	server.config = &Config{MessageEncoding: EncodingJSON}
	server.endpointRepo = endpoints
	server.propagatedAttachments = endpoints
	server.orgResolver = &fakeOrgResolver{tenantToOrg: make(map[int64]uuid.UUID), orgToTenant: make(map[uuid.UUID]int64)}
	sessions := &recordingAttachSessions{}
	server.attachPersistence = sessions
	return &uniformFixture{server: server, endpoints: endpoints, sessions: sessions, events: events}
}

// attachment is the owner's endpoint attachment as decided.
func (f *uniformFixture) attachment(bidi bool) AttachPropagate {
	decidedAt := uniformDecidedAt
	return AttachPropagate{
		Endpoint: PropagatedEndpoint{EUI: TestEpEui01, TenantID: uniformOwnerTenant, ID: uniformEndpointID, DecidedAt: &decidedAt},
		NwkSnKey: testPresharedKey(),
		ShAddr:   0x1505,
		Bidi:     bidi,
	}
}

// respond answers the last propagate of the command the station was sent; a
// non-zero result, which the wire format does not carry, goes straight to the
// response handler.
func (f *uniformFixture) respond(t *testing.T, session *Session, conn *bsscitest.TestConn, command string, result int) {
	t.Helper()
	sent := conn.LastMessage(command)
	require.NotNil(t, sent, "the station was sent %s", command)
	opID := int64(sent["opId"].(float64))
	if command == mioty.CmdAttachPropagate {
		response := map[string]interface{}{"command": mioty.CmdAttachPropagateResponse, "opId": opID, "result": int64(result)}
		require.NoError(t, f.server.CallHandleAttachPropagateResponse(session,
			&Message{Command: mioty.CmdAttachPropagateResponse, OpId: opID, Data: response}, response))
		return
	}
	response := map[string]interface{}{"command": mioty.CmdDetachPropagateResponse, "opId": opID, "result": int64(result)}
	require.NoError(t, f.server.CallHandleDetachPropagateResponse(session,
		&Message{Command: mioty.CmdDetachPropagateResponse, OpId: opID, Data: response}, response))
}

// pendingRecord returns the recovery record of the last propagate of the
// command the station was sent.
func (f *uniformFixture) pendingRecord(t *testing.T, session *Session, conn *bsscitest.TestConn, command string) map[string]interface{} {
	t.Helper()
	sent := conn.LastMessage(command)
	require.NotNil(t, sent)
	pending := f.server.pendingOperationOrWarn(session, int64(sent["opId"].(float64)))
	require.NotNil(t, pending)
	return pending.Metadata
}

// connect registers a station session of the tenant.
func (f *uniformFixture) connect(id string, bsEUI uint64, tenantID int64, bidi, handshakeComplete bool) (*Session, *bsscitest.TestConn) {
	conn := &bsscitest.TestConn{Encoding: EncodingJSON}
	session := &Session{
		ProtocolSessionState: ProtocolSessionState{
			ID:                id,
			BaseStationEUI:    bsEUI,
			ResolvedTenantID:  tenantID,
			DbSessionID:       int64(len(id)),
			Encoding:          EncodingJSON,
			SessionUUID:       uuidBytes(),
			HandshakeComplete: handshakeComplete,
		},
		Conn:          conn,
		Bidirectional: bidi,
	}
	f.server.RegisterSession(session)
	return session, conn
}

// connectShared registers a station session of the tenant approved for the
// shared network.
func (f *uniformFixture) connectShared(id string, bsEUI uint64, tenantID int64, bidi, handshakeComplete bool) (*Session, *bsscitest.TestConn) {
	session, conn := f.connect(id, bsEUI, tenantID, bidi, handshakeComplete)
	session.NetworkApproved = true
	return session, conn
}

// eventsNamingTheEndpoint returns the tenants of the events that name the
// endpoint's EUI anywhere a tenant's operator reads it.
func (f *uniformFixture) eventsNamingTheEndpoint() []string {
	eui := mioty.FormatEUI64(TestEpEui01)
	var tenants []string
	for _, event := range f.events.recorded() {
		if strings.Contains(event.Title+event.Description+event.SourceName+string(event.Details), eui) {
			tenants = append(tenants, event.TenantID)
		}
	}
	return tenants
}

// A station approved for the shared network is a propagation target of every
// tenant's endpoint (RADIO §3.7.1.2); any other station only of its own
// tenant's. A station in its handshake is no target, and the station an
// over-the-air operation was heard at is left out (BSSCI §5.8).
func TestPropagationTargetsAreTheStationsWhoseReachIncludesTheEndpoint(t *testing.T) {
	f := newUniformFixture(t, false)
	f.connect("station-of-the-owner", TestBsEui01, uniformOwnerTenant, true, true)
	f.connectShared("approved-station-of-another-tenant", TestBsEui02, uniformStationTenant, true, true)
	f.connect("station-of-another-tenant", TestBsEui03, uniformStationTenant, true, true)
	f.connectShared("approved-station-in-its-handshake", TestBsEui04, uniformStationTenant, true, false)

	ownersEndpoint := []string{"station-of-the-owner", "approved-station-of-another-tenant"}
	assert.ElementsMatch(t, ownersEndpoint, f.server.propagationTargetIDs(noExcludedSession, attachmentAudience(uniformOwnerTenant)))
	assert.ElementsMatch(t, []string{"approved-station-of-another-tenant"}, f.server.propagationTargetIDs("station-of-the-owner", attachmentAudience(uniformOwnerTenant)))
	assert.Equal(t, len(ownersEndpoint), f.server.PropagationTargetCount(uniformOwnerTenant))
	assert.ElementsMatch(t, []string{"approved-station-of-another-tenant", "station-of-another-tenant"},
		f.server.propagationTargetIDs(noExcludedSession, attachmentAudience(uniformStationTenant)))

	var snapshotIDs []string
	for _, station := range f.server.ConnectedSessionsSnapshot(uniformOwnerTenant) {
		snapshotIDs = append(snapshotIDs, station.ID)
		_, ownOnly := station.Reach.OwnTenant()
		assert.Equal(t, station.ID == "station-of-the-owner", ownOnly, "%s carries its reach", station.ID)
	}
	assert.ElementsMatch(t, ownersEndpoint, snapshotIDs)
}

// Attach and detach propagates of an endpoint reach the owner's stations and
// the approved stations of every tenant, never another tenant's station that
// is not approved: it would be handed the endpoint's session key.
func TestPropagatesReachOnlyTheStationsWhoseReachIncludesTheEndpoint(t *testing.T) {
	f := newUniformFixture(t, false)
	_, ownConn := f.connect("station-of-the-owner", TestBsEui01, uniformOwnerTenant, true, true)
	_, approvedConn := f.connectShared("approved-station-of-another-tenant", TestBsEui02, uniformStationTenant, true, true)
	_, foreignConn := f.connect("station-of-another-tenant", TestBsEui03, uniformStationTenant, true, true)

	assert.Empty(t, f.server.SendAttachPropagateToAll(f.attachment(false)))
	assert.Empty(t, f.server.SendDetachPropagateToAll(f.attachment(false).Endpoint))

	for name, conn := range map[string]*bsscitest.TestConn{"owner's station": ownConn, "approved station of another tenant": approvedConn} {
		assert.True(t, conn.SeenCommand(mioty.CmdAttachPropagate), "%s gets the attPrp", name)
		assert.True(t, conn.SeenCommand(mioty.CmdDetachPropagate), "%s gets the detPrp", name)
	}
	assert.Empty(t, foreignConn.SentMessages, "the station of another tenant that is not approved is sent nothing")
}

// A propagate addressed to one station is refused when the endpoint is outside
// its reach, whichever sender asks: nothing reaches the station and nothing
// is recorded.
func TestPropagateToAStationOutsideTheEndpointsReachIsRefused(t *testing.T) {
	f := newUniformFixture(t, true)
	session, conn := f.connect("station-of-another-tenant", TestBsEui02, uniformStationTenant, true, true)

	err := f.server.SendAttachPropagate(session.ID, f.attachment(true))
	require.Error(t, err)
	assert.Contains(t, err.Error(), ResolveErrorMessage(errPropagateOutsideReach))
	err = f.server.SendDetachPropagate(session.ID, f.attachment(true).Endpoint)
	require.Error(t, err)
	assert.Contains(t, err.Error(), ResolveErrorMessage(errPropagateOutsideReach))

	assert.Empty(t, conn.SentMessages)
	assert.Empty(t, f.events.recorded())
	assert.Empty(t, f.endpoints.propagatedMarks)
}

// A propagate only informs the station (BSSCI §5.8, §5.9): completing one at
// a station of another tenant marks the attachment propagated for the owner
// without making that station the serving one, writes no counter, key or
// session, and names the endpoint in no event of any tenant.
func TestPropagateToAnotherTenantsStationOnlyMarksTheOwnersAttachment(t *testing.T) {
	f := newUniformFixture(t, true)
	session, conn := f.connectShared("station-of-another-tenant", TestBsEui02, uniformStationTenant, true, true)

	require.NoError(t, f.server.SendAttachPropagate(session.ID, f.attachment(true)))
	f.respond(t, session, conn, mioty.CmdAttachPropagate, 0)
	require.True(t, conn.SeenCommand(mioty.CmdAttachPropagateComplete), "the attach propagate completes")
	require.NoError(t, f.server.SendDetachPropagate(session.ID, f.attachment(true).Endpoint))
	f.respond(t, session, conn, mioty.CmdDetachPropagate, 0)
	require.True(t, conn.SeenCommand(mioty.CmdDetachPropagateComplete), "the detach propagate completes")

	assert.Equal(t, []propagatedMark{{tenantID: uniformOwnerTenant, endpointID: uniformEndpointID, asOf: uniformDecidedAt}},
		f.endpoints.propagatedMarks, "the owner's attachment is marked propagated as decided, and the foreign completer is not recorded")
	assert.Zero(t, f.endpoints.updates, "no endpoint row is rewritten")
	assert.Empty(t, f.endpoints.attachmentStateCalls, "the station that last heard the endpoint does not move")
	assert.Zero(t, f.sessions.persisted, "no endpoint session is stored")
	assert.Empty(t, f.eventsNamingTheEndpoint())
	for _, event := range f.events.recorded() {
		assert.NotEqual(t, strconv.FormatInt(uniformStationTenant, 10), event.TenantID, "event %q", event.EventType)
	}
}

// A unidirectional station still receives a bidirectional endpoint's uplinks,
// so it is sent the attachment (BSSCI §5.8.1 bidi describes the endpoint).
func TestUnidirectionalStationIsSentABidirectionalEndpointsAttachment(t *testing.T) {
	f := newUniformFixture(t, true)
	session, conn := f.connectShared("unidirectional-station", TestBsEui02, uniformStationTenant, false, true)

	require.NoError(t, f.server.SendAttachPropagate(session.ID, f.attachment(true)))

	sent := conn.LastMessage(mioty.CmdAttachPropagate)
	require.NotNil(t, sent)
	assert.Equal(t, true, sent["bidi"])
	assert.Empty(t, f.eventsNamingTheEndpoint())
}

// An attach propagate is sent only while the attachment it carries stands: a
// detachment decided after the snapshot, or an endpoint deleted meanwhile, is
// never undone at the station, and the skip records nothing.
func TestAttachPropagateOfAnAttachmentNoLongerStandingIsNotSent(t *testing.T) {
	for name, change := range map[string]func(*uniformFixture){
		"detached": func(f *uniformFixture) { f.endpoints.endpoints[TestEpEui01].EpStatus = endpoint.EndpointStatusDetached },
		"deleted":  func(f *uniformFixture) { delete(f.endpoints.endpoints, TestEpEui01) },
		"attaching": func(f *uniformFixture) {
			f.endpoints.endpoints[TestEpEui01].EpStatus = endpoint.EndpointStatusAttaching
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newUniformFixture(t, false)
			session, conn := f.connectShared("station-of-another-tenant", TestBsEui02, uniformStationTenant, true, true)
			change(f)

			require.NoError(t, f.server.SendAttachPropagate(session.ID, f.attachment(false)))

			assert.False(t, conn.SeenCommand(mioty.CmdAttachPropagate))
			assert.Empty(t, f.events.recorded())
			assert.Empty(t, f.endpoints.propagatedMarks)
		})
	}
}

// An attach propagate names its owner; one without is refused before
// anything is sent, never filed under the station's tenant.
func TestAttachPropagateWithoutAnOwnerIsRefused(t *testing.T) {
	f := newUniformFixture(t, false)
	session, conn := f.connectShared("station-of-another-tenant", TestBsEui02, uniformStationTenant, true, true)
	orphan := f.attachment(false)
	orphan.Endpoint = PropagatedEndpoint{EUI: TestEpEui01}

	err := f.server.SendAttachPropagate(session.ID, orphan)

	require.Error(t, err)
	assert.Contains(t, err.Error(), ResolveErrorMessage(errPropagateOwnerUnknown))
	assert.False(t, conn.SeenCommand(mioty.CmdAttachPropagate))
}

// A deleted endpoint's key is still revoked at every station, approved for
// the shared network or not (BSSCI §5.9.1); its recovery record names no
// tenant rather than the station's.
func TestDetachPropagateOfADeletedEndpointIsSentWithoutAnOwner(t *testing.T) {
	f := newUniformFixture(t, false)
	delete(f.endpoints.endpoints, TestEpEui01)
	session, conn := f.connect("station-of-another-tenant", TestBsEui02, uniformStationTenant, true, true)

	require.NoError(t, f.server.SendDetachPropagate(session.ID, PropagatedEndpoint{EUI: TestEpEui01}))

	require.True(t, conn.SeenCommand(mioty.CmdDetachPropagate))
	record := f.pendingRecord(t, session, conn, mioty.CmdDetachPropagate)
	assert.NotContains(t, record, metadataKeyTenantID)
	f.respond(t, session, conn, mioty.CmdDetachPropagate, 1)
	assert.Empty(t, f.events.recorded(), "a rejection without a known owner is only logged")
}

// A station of another tenant that rejects a propagate is the record of that
// tenant: the owner is told the endpoint's propagate failed without the
// station being named, and the station's tenant is told nothing about the
// endpoint.
func TestPropagateRejectedByAnotherTenantsStationIsReportedToTheOwnerOnly(t *testing.T) {
	for command, title := range map[string]string{
		mioty.CmdAttachPropagate: TitleAttachPropagateFailedOnForeignStation,
		mioty.CmdDetachPropagate: TitleDetachPropagateFailedOnForeignStation,
	} {
		t.Run(command, func(t *testing.T) {
			f := newUniformFixture(t, true)
			session, conn := f.connectShared("station-of-another-tenant", TestBsEui02, uniformStationTenant, true, true)
			if command == mioty.CmdAttachPropagate {
				require.NoError(t, f.server.SendAttachPropagate(session.ID, f.attachment(true)))
			} else {
				require.NoError(t, f.server.SendDetachPropagate(session.ID, f.attachment(true).Endpoint))
			}

			f.respond(t, session, conn, command, 1)

			events := f.events.recorded()
			require.Len(t, events, 1, "one endpoint event for the owner")
			assert.Equal(t, strconv.FormatInt(uniformOwnerTenant, 10), events[0].TenantID)
			assert.Equal(t, mioty.SourceTypeEndpoint, events[0].SourceType)
			assert.Equal(t, fmt.Sprintf(title, mioty.FormatEUI64(TestEpEui01)), events[0].Title)
			var details map[string]interface{}
			require.NoError(t, json.Unmarshal(events[0].Details, &details))
			assert.Equal(t, BaseStationNone, details[models.EventDetailKeyBsEui])
			assert.NotContains(t, string(events[0].Details), mioty.FormatEUI64(TestBsEui02))
			assert.Empty(t, f.endpoints.propagatedMarks)
		})
	}
}

// A ulDataTx leaves only through the caller's own stations and only for an
// endpoint the caller owns (BSSCI §5.11): another tenant's station is refused
// when named and never picked, and another tenant's endpoint is refused.
func TestULDataTransmitStaysWithinTheCallersTenant(t *testing.T) {
	f := newUniformFixture(t, true)
	_, foreignConn := f.connectShared("station-of-another-tenant", TestBsEui02, uniformStationTenant, true, true)
	transmit := &mioty.ULDataTransmit{EpEui: TestEpEui01, ShAddr: 0x1505, UserData: []byte{1}}
	ctx := testutil.TestContext()

	foreign := uint64(TestBsEui02)
	_, _, err := f.server.ScheduleULDataTransmit(ctx, uniformOwnerTenant, transmit, &foreign)
	require.ErrorIs(t, err, ErrBaseStationTenantMismatch)

	_, _, err = f.server.ScheduleULDataTransmit(ctx, uniformOwnerTenant, transmit, nil)
	require.ErrorIs(t, err, scheduler.ErrSchedulerNoResources, "another tenant's station is never picked")

	_, _, err = f.server.ScheduleULDataTransmit(ctx, uniformStationTenant, transmit, &foreign)
	require.ErrorIs(t, err, ErrEndpointNotOwned, "the station's tenant cannot transmit for the owner's endpoint")
	assert.Empty(t, foreignConn.SentMessages, "nothing reached the station")

	f.connect("station-of-the-owner", TestBsEui03, uniformOwnerTenant, true, true)
	_, bsEUI, err := f.server.ScheduleULDataTransmit(ctx, uniformOwnerTenant, transmit, nil)
	require.NoError(t, err)
	assert.Equal(t, uint64(TestBsEui03), bsEUI)
}

// A ulDataTx carries what an uplink can carry, whichever service asks for it.
func TestULDataTransmitPayloadLimit(t *testing.T) {
	f := newUniformFixture(t, true)
	_, conn := f.connect("station-of-the-owner", TestBsEui03, uniformOwnerTenant, true, true)
	transmit := &mioty.ULDataTransmit{EpEui: TestEpEui01, ShAddr: 0x1505, UserData: make([]byte, mioty.MaxULUserDataBytes+1)}

	_, _, err := f.server.ScheduleULDataTransmit(testutil.TestContext(), uniformOwnerTenant, transmit, nil)
	require.ErrorIs(t, err, ErrULUserDataTooLong)
	assert.Empty(t, conn.SentMessages, "nothing reached the station")

	transmit.UserData = transmit.UserData[:mioty.MaxULUserDataBytes]
	_, _, err = f.server.ScheduleULDataTransmit(testutil.TestContext(), uniformOwnerTenant, transmit, nil)
	require.NoError(t, err)
}

// sessionRecordingPropagation records the stations each endpoint propagate is sent to.
type sessionRecordingPropagation struct {
	noopPropagationService
	mu       sync.Mutex
	stations []string
}

func (p *sessionRecordingPropagation) TriggerEndpointPropagate(_ context.Context, _ int64, sessions []propagation.BaseStationSession) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, session := range sessions {
		p.stations = append(p.stations, session.ID)
	}
	return nil
}

// After a completed over-the-air attach the attachment is sent to the other
// stations of every tenant (BSSCI §5.8, §5.8.2); the station that heard the
// attach already holds it.
func TestOverTheAirAttachIsPropagatedToTheOtherStationsOfEveryTenant(t *testing.T) {
	f := newAttachRoamingFixture(t, nil)
	recorder := &sessionRecordingPropagation{}
	f.server.propagationSvc = recorder
	f.server.RegisterSession(f.session)
	f.server.RegisterSession(&Session{ProtocolSessionState: ProtocolSessionState{
		ID: "station-of-the-owner", BaseStationEUI: TestBsEui02, ResolvedTenantID: attachRoamingOwnerTenant, HandshakeComplete: true,
	}, Conn: &bsscitest.TestConn{Encoding: EncodingJSON}})

	f.attach(t)
	f.assertServedForOwner(t)
	complete := map[string]interface{}{"command": mioty.CmdAttachComplete, "opId": int64(1)}
	require.NoError(t, f.server.CallHandleMessage(f.session, &Message{Command: mioty.CmdAttachComplete, OpId: 1, Data: complete}, complete))
	f.server.wg.Wait()

	assert.Equal(t, []string{"station-of-the-owner"}, recorder.stations)
}

// The station that serves an over-the-air attach is recorded as the one that
// last heard the endpoint (radio §3.7.1.2); a propagate never records it.
func TestOverTheAirAttachRecordsTheStationThatHeardTheEndpoint(t *testing.T) {
	f := newAttachRoamingFixture(t, nil)
	f.attach(t)

	persisted := f.persistence.persisted()
	require.Len(t, persisted, 1)
	assert.Equal(t, f.session.BaseStationEUIBytes(), persisted[0].EndpointUpdates.LastAttachedBsEui)
}
