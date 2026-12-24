package bssci

import (
	"context"
	"encoding/binary"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/propagation"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/testutil"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/mioty"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

type recordingJoins struct {
	mu        sync.Mutex
	reserved  []JoinReservation
	completed []JoinCompletion
	standing  bool
	reserveFn func() error
}

func (r *recordingJoins) ReserveJoin(_ context.Context, join JoinReservation) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.reserveFn != nil {
		if err := r.reserveFn(); err != nil {
			return err
		}
	}
	r.reserved = append(r.reserved, join)
	return nil
}

func (r *recordingJoins) CompleteJoin(_ context.Context, join JoinCompletion) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.completed = append(r.completed, join)
	return r.standing, nil
}

func newRulesAttachFixture(t *testing.T, edit func(*models.EndPoint)) (*attachFixture, *recordingJoins) {
	t.Helper()
	var eui models.EUI
	binary.BigEndian.PutUint64(eui[:], TestEpEui01)
	endpoint := &models.EndPoint{
		ID: 3201, EUI: eui, TenantID: attachResponseTenant, NwkSnKey: testPresharedKey(),
		Bidi: true, RulesStatus: models.RulesActive,
	}
	if edit != nil {
		edit(endpoint)
	}
	f := newAttachFixture(t, endpoint, attachResponseTenant, nil)
	joins := &recordingJoins{standing: true}
	f.server.joins = joins
	return f, joins
}

func (f *attachFixture) complete(t *testing.T) {
	t.Helper()
	data := map[string]interface{}{"command": mioty.CmdAttachComplete, "opId": int64(1)}
	require.NoError(t, f.server.CallHandleMessage(f.session, &Message{Command: mioty.CmdAttachComplete, OpId: 1, Data: data}, data))
}

func TestJoinOnTheNewRulesIsReservedNotWritten(t *testing.T) {
	f, joins := newRulesAttachFixture(t, nil)

	f.attach(t)

	f.attachResponse(t)
	assert.Empty(t, f.persistence.persisted(), "the endpoint is not written before the station confirms")
	require.Len(t, joins.reserved, 1)
	assert.Equal(t, int64(3201), joins.reserved[0].Record.EndpointID)
	assert.Empty(t, joins.completed)
}

func TestJoinOnTheNewRulesCompletesWhenTheStationConfirms(t *testing.T) {
	f, joins := newRulesAttachFixture(t, nil)
	f.attach(t)

	f.complete(t)

	require.Len(t, joins.completed, 1)
	assert.Equal(t, int64(3201), joins.completed[0].EndpointID)
	assert.Equal(t, int64(1), joins.completed[0].OperationID)
}

func TestJoinThatNoLongerStandsIsNotAnnounced(t *testing.T) {
	f, joins := newRulesAttachFixture(t, nil)
	joins.standing = false
	f.attach(t)

	f.complete(t)

	require.Len(t, joins.completed, 1)
	assert.Empty(t, f.events.created, "an ended join is not announced")
}

func TestJoinHeldByAnotherStationIsRefused(t *testing.T) {
	f, joins := newRulesAttachFixture(t, nil)
	joins.reserveFn = func() error { return ErrJoinInProgress }

	f.attach(t)

	code, message := f.conn.LastError()
	assert.Equal(t, POSIX_EAGAIN, code)
	assert.Equal(t, ResolveErrorMessage(errJoinInProgress), message)
	assert.False(t, f.conn.SeenCommand(mioty.CmdAttachResponse))
}

func TestSendOnlyAndPreAttachedEndpointsDoNotJoinOnTheNewRules(t *testing.T) {
	for name, edit := range map[string]func(*models.EndPoint){
		"send only":    func(e *models.EndPoint) { e.Bidi = false },
		"pre-attached": func(e *models.EndPoint) { e.PreAttach = true },
	} {
		t.Run(name, func(t *testing.T) {
			f, joins := newRulesAttachFixture(t, edit)

			f.attach(t)

			code, message := f.conn.LastError()
			assert.Equal(t, POSIX_EPERM, code)
			assert.Equal(t, ResolveErrorMessage(errJoinNotAllowed), message)
			assert.False(t, f.conn.SeenCommand(mioty.CmdAttachResponse))
			assert.Empty(t, joins.reserved)
		})
	}
}

func TestSendOnlyEndpointStillJoinsOnThePreviousRules(t *testing.T) {
	f, _ := newRulesAttachFixture(t, func(e *models.EndPoint) { e.Bidi = false; e.RulesStatus = models.RulesPrevious })

	f.attach(t)

	f.attachResponse(t)
	assert.Len(t, f.persistence.persisted(), 1)
}

func TestAPreAttachedEndpointJoinsOnThePreviousRulesOnlyThroughAStationOfItsOwnCompany(t *testing.T) {
	const otherCompany = attachResponseTenant + 1
	for name, c := range map[string]struct {
		preAttach bool
		station   int64
		admitted  bool
	}{
		"pre-attached, own station":             {preAttach: true, station: attachResponseTenant, admitted: true},
		"pre-attached, another company's":       {preAttach: true, station: otherCompany},
		"joins over the air, another company's": {station: otherCompany, admitted: true},
	} {
		t.Run(name, func(t *testing.T) {
			f, _ := newRulesAttachFixture(t, func(e *models.EndPoint) { e.PreAttach = c.preAttach; e.RulesStatus = models.RulesPrevious })
			f.session.ResolvedTenantID = c.station
			roaming := &attachRecordingRoaming{}
			f.server.roamingSvc = roaming

			f.attach(t)

			if c.admitted {
				f.attachResponse(t)
				assert.Len(t, f.persistence.persisted(), 1)
				return
			}
			code, message := f.conn.LastError()
			assert.Equal(t, POSIX_EPERM, code)
			assert.Equal(t, ResolveErrorMessage(errJoinNotAllowed), message)
			assert.Empty(t, f.persistence.persisted(), "the endpoint keeps its key")
			assert.Zero(t, roaming.attaches, "a refused join is no visit")
		})
	}
}

func TestAJoinProvedByAReadingIsAnnouncedOnceAndALateConfirmationAnnouncesNothing(t *testing.T) {
	f, joins := newRulesAttachFixture(t, nil)
	joins.standing = false
	f.attach(t)
	f.server.sessions.mu.Lock()
	f.server.sessions.byID[f.session.ID] = f.session
	f.server.sessions.mu.Unlock()
	reading := DecidedReading{
		OwnerTenantID: attachResponseTenant, EpEUI: TestEpEui01, StationSessionID: f.session.DbSessionID,
		Join: &ProvedJoin{EndpointID: 3201, AttachCnt: 5, RxTime: 1},
	}

	f.server.ReadingDecided(testutil.TestContext(), reading)
	announced := len(f.events.created)
	f.complete(t)

	assert.Equal(t, 1, announced, "the join the reading proved is announced once")
	assert.Len(t, f.events.created, announced, "the station's late confirmation of the ended join announces nothing")
}

func TestAReadingWithoutAProvedJoinAnnouncesNoJoin(t *testing.T) {
	f, _ := newRulesAttachFixture(t, nil)
	f.server.sessions.mu.Lock()
	f.server.sessions.byID[f.session.ID] = f.session
	f.server.sessions.mu.Unlock()

	f.server.ReadingDecided(testutil.TestContext(), DecidedReading{OwnerTenantID: attachResponseTenant, EpEUI: TestEpEui01, StationSessionID: f.session.DbSessionID})

	assert.Empty(t, f.events.created)
}

// capturingPropagation records the stations each propagate is sent to.
type capturingPropagation struct {
	noopPropagationService
	mu      sync.Mutex
	targets [][]string
	sent    chan struct{}
}

func newCapturingPropagation() *capturingPropagation {
	return &capturingPropagation{sent: make(chan struct{}, 1)}
}

func (c *capturingPropagation) TriggerEndpointPropagate(_ context.Context, _ int64, stations []propagation.BaseStationSession) error {
	ids := make([]string, 0, len(stations))
	for _, station := range stations {
		ids = append(ids, station.ID)
	}
	c.mu.Lock()
	c.targets = append(c.targets, ids)
	c.mu.Unlock()
	c.sent <- struct{}{}
	return nil
}

func (f *attachFixture) otherLiveStation(id string) {
	f.server.sessions.byID[id] = &Session{ProtocolSessionState: ProtocolSessionState{ID: id, BaseStationEUI: TestBsEui01 + 1, DbSessionID: 2, HandshakeComplete: true}}
}

func TestJoinOnTheNewRulesIsAnnouncedWithoutDecidingItAgain(t *testing.T) {
	f, _ := newRulesAttachFixture(t, nil)
	f.attach(t)

	f.complete(t)

	decider := f.server.attachmentDecider.(*repositoryDecider)
	assert.Empty(t, decider.decisions, "the join decided the attachment in its own transaction")
	assert.Len(t, decider.announced, 1)
}

func TestJoinOnThePreviousRulesIsStillDecidedAfterTheCompletion(t *testing.T) {
	f, _ := newRulesAttachFixture(t, func(endpoint *models.EndPoint) { endpoint.RulesStatus = models.RulesPrevious })
	f.attach(t)

	f.complete(t)

	decider := f.server.attachmentDecider.(*repositoryDecider)
	assert.Len(t, decider.decisions, 1)
	assert.Empty(t, decider.announced)
}

func TestJoinOnTheNewRulesIsPropagatedToEveryStationExceptTheOneThatCarriedIt(t *testing.T) {
	f, _ := newRulesAttachFixture(t, nil)
	captured := newCapturingPropagation()
	f.server.propagationSvc = captured
	f.server.sessions.byID[f.session.ID] = f.session
	f.otherLiveStation("second-station")
	f.attach(t)

	f.complete(t)

	<-captured.sent
	require.Len(t, captured.targets, 1)
	assert.Equal(t, []string{"second-station"}, captured.targets[0], "the carrier holds the session; the others are told")
}

func TestJoinProvedByAReadingAtAnotherStationSendsTheSessionToThatStationToo(t *testing.T) {
	f, _ := newRulesAttachFixture(t, nil)
	captured := newCapturingPropagation()
	f.server.propagationSvc = captured
	f.server.sessions.byID[f.session.ID] = f.session
	f.otherLiveStation("carrier-station")

	f.server.announceProvedJoin(f.session, DecidedReading{
		OwnerTenantID: attachResponseTenant, EpEUI: TestEpEui01, StationSessionID: f.session.DbSessionID,
		Join: &ProvedJoin{EndpointID: 3201, AttachCnt: 1, CarriedBy: 2},
	})

	<-captured.sent
	require.Len(t, captured.targets, 1)
	assert.Equal(t, []string{f.session.ID}, captured.targets[0], "the station that heard the proof did not carry the join")
}
