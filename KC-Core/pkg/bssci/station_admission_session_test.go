package bssci

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/basestation"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/testutil"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/mioty"
)

// sessionOrgEnforcement turns on per-organization tenant enforcement in this fixture.
const sessionOrgEnforcement = true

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

// A change of what admitted a station (its certificate or EUI) ends its live
// session: the session leaves the live map and the resume index, its
// connection is closed, the station is shown offline, and nothing is left.
func TestCloseSessionByEUI_EndsTheLiveSession(t *testing.T) {
	server := newResumeReissueServer(t)
	server.config.StatusRequestInitialDelay = time.Hour
	registry := &offlineCountingRegistry{}
	server.connectionRegistry = registry
	conn := &countingConn{}
	live := newActivationSession("admitted-session", conn)
	t.Cleanup(func() { stopSessionStatus(live) })
	require.NoError(t, server.handleConnectComplete(live, &Message{Command: mioty.CmdConnectComplete}, nil))
	require.NotNil(t, server.GetSessionByEUI(TestBsEui01))
	ending := &endingSessions{SessionService: server.sessionSvc}
	server.sessionSvc = ending

	assert.True(t, server.CloseSessionByEUI(testutil.TestContext(), TestBsEui01))

	assert.Nil(t, server.GetSessionByEUI(TestBsEui01), "the session is no longer live")
	assert.Equal(t, []string{live.ID}, ending.terminated, "the session record is terminated, so it is never resumed")
	assert.Equal(t, []string{live.ID}, ending.removed, "and it leaves the resume index")
	assert.Positive(t, conn.closes, "the station is disconnected and reconnects")
	assert.Equal(t, int32(1), registry.offlineTransitions.Load(), "the station is shown offline until it reconnects")
	assert.False(t, server.CloseSessionByEUI(testutil.TestContext(), TestBsEui01), "nothing left to end")
}

// A connect admitted before the station changed (a certificate reissue, a new
// EUI) never goes live: it is refused at conCmp, while a
// connect admitted afterwards goes live as usual.
func TestConnectAdmittedBeforeTheStationChangedIsRefused(t *testing.T) {
	server := newResumeReissueServer(t)
	server.config.StatusRequestInitialDelay = time.Hour
	stale := newActivationSession("admitted-before-the-change", &countingConn{})
	t.Cleanup(func() { stopSessionStatus(stale) })
	stale.admissionEpoch = server.sessions.admissionEpoch(TestBsEui01)

	server.CloseSessionByEUI(testutil.TestContext(), TestBsEui01)

	err := server.handleConnectComplete(stale, &Message{Command: mioty.CmdConnectComplete}, nil)
	require.ErrorIs(t, err, ErrStationAdmissionChanged)
	assert.Nil(t, server.GetSessionByEUI(TestBsEui01), "the refused connect is not live")

	fresh := newActivationSession("admitted-after-the-change", &countingConn{})
	t.Cleanup(func() { stopSessionStatus(fresh) })
	fresh.admissionEpoch = server.sessions.admissionEpoch(TestBsEui01)
	require.NoError(t, server.handleConnectComplete(fresh, &Message{Command: mioty.CmdConnectComplete}, nil))
	live, ok := server.GetSessionByEUI(TestBsEui01).(*Session)
	require.True(t, ok)
	assert.Equal(t, fresh.ID, live.ID)
}

// The admission epoch is per station: another station's change leaves a
// connect alone.
func TestAdmissionChangeOfAnotherStationLeavesTheConnectAlone(t *testing.T) {
	server := newResumeReissueServer(t)
	server.config.StatusRequestInitialDelay = time.Hour
	session := newActivationSession("other-station-changed", &countingConn{})
	t.Cleanup(func() { stopSessionStatus(session) })

	server.CloseSessionByEUI(testutil.TestContext(), TestBsEui02)

	require.NoError(t, server.handleConnectComplete(session, &Message{Command: mioty.CmdConnectComplete}, nil))
	assert.NotNil(t, server.GetSessionByEUI(TestBsEui01))
}

// admissionChangingRegistry changes the station while its row is being read,
// as a certificate reissue can land during a connect.
type admissionChangingRegistry struct {
	interopConnectionService
	server *Server
}

func (r admissionChangingRegistry) GetBaseStationGlobal(ctx context.Context, eui [8]byte) (*basestation.BaseStation, error) {
	r.server.CloseSessionByEUI(ctx, mioty.EUI64FromBytes(eui[:]))
	return r.interopConnectionService.GetBaseStationGlobal(ctx, eui)
}

// A connect that read the station's row while the station changed was
// admitted under the station as it was before, so it never goes live.
func TestConnectThatReadTheStationDuringAChangeIsRefused(t *testing.T) {
	server := newResumeReissueServer(t)
	server.config.StatusRequestInitialDelay = time.Hour
	server.connectionRegistry = admissionChangingRegistry{server: server}
	session := newActivationSession("read-during-the-change", &countingConn{})
	t.Cleanup(func() { stopSessionStatus(session) })

	_, admitted := server.admitStation(testutil.TestContext(), session)
	require.True(t, admitted)

	err := server.handleConnectComplete(session, &Message{Command: mioty.CmdConnectComplete}, nil)
	require.ErrorIs(t, err, ErrStationAdmissionChanged)
	assert.Nil(t, server.GetSessionByEUI(TestBsEui01))
}

// orderRecordingBinder and orderRecordingRegistry note the order in which
// admission reads the station and binds the certificate.
type orderRecordingBinder struct {
	StationCertificateBinder
	steps *[]string
}

func (b orderRecordingBinder) BindStationCertificate(ctx context.Context, claim StationCertificateClaim) error {
	*b.steps = append(*b.steps, "bind certificate")
	return b.StationCertificateBinder.BindStationCertificate(ctx, claim)
}

type orderRecordingRegistry struct {
	BaseStationConnectionRegistry
	steps *[]string
}

func (r orderRecordingRegistry) GetBaseStationGlobal(ctx context.Context, eui [8]byte) (*basestation.BaseStation, error) {
	*r.steps = append(*r.steps, "read station")
	return r.BaseStationConnectionRegistry.GetBaseStationGlobal(ctx, eui)
}

// Admission reads the station once, settles its tenant and only then binds
// the certificate to it.
func TestAdmissionReadsTheStationOnceBeforeBindingTheCertificate(t *testing.T) {
	server := newResumeReissueServer(t)
	var steps []string
	server.stationCertificates = orderRecordingBinder{StationCertificateBinder: server.stationCertificates, steps: &steps}
	server.connectionRegistry = orderRecordingRegistry{BaseStationConnectionRegistry: server.connectionRegistry, steps: &steps}
	session := newActivationSession("bind-then-read", &countingConn{})

	_, admitted := server.admitStation(testutil.TestContext(), session)

	require.True(t, admitted)
	assert.Equal(t, []string{"read station", "bind certificate"}, steps)
}

// Under organization enforcement a certificate of another tenant, such as one
// issued to a previous owner of the EUI, is refused before it can pin itself
// to the station.
func TestAdmissionNeverBindsACertificateOfAnotherTenant(t *testing.T) {
	server := newResumeReissueServer(t)
	server.config.OrgEnforcementEnabled = sessionOrgEnforcement
	var steps []string
	server.stationCertificates = orderRecordingBinder{StationCertificateBinder: server.stationCertificates, steps: &steps}
	server.connectionRegistry = orderRecordingRegistry{BaseStationConnectionRegistry: server.connectionRegistry, steps: &steps}
	session := newActivationSession("previous-owner", &countingConn{})
	station, err := server.connectionRegistry.GetBaseStationGlobal(testutil.TestContext(), mioty.EUI64(session.BaseStationEUI).ToBytes())
	require.NoError(t, err)
	session.ResolvedTenantID = station.TenantID + 1
	steps = nil

	_, admitted := server.admitStation(testutil.TestContext(), session)

	assert.False(t, admitted)
	assert.Equal(t, []string{"read station"}, steps)
}
