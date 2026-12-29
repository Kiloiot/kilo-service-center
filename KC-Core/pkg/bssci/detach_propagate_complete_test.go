package bssci_test

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"sync"
	"testing"
	"time"

	bsscitest "github.com/Kiloiot/kilo-service-center/KC-Core/pkg/bssci/testutil"

	bssci "github.com/Kiloiot/kilo-service-center/KC-Core/pkg/bssci"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/logger"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/testutil"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/interfaces"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/mioty"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
	"github.com/jmoiron/sqlx"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/vmihailenco/msgpack/v5"
)

// --- Mock Implementations for Detach Propagate Complete Integration Tests ---
// Reuses patterns from attach_propagate_integration_test.go

// detPrpTestConn is a minimal mock connection. It captures every Write so tests can
// decode the msgpack payload frame written by sendMessage (header then payload).
type detPrpTestConn struct {
	net.Conn
	mu     sync.Mutex
	frames [][]byte
}

func (m *detPrpTestConn) Write(b []byte) (n int, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	clone := make([]byte, len(b))
	copy(clone, b)
	m.frames = append(m.frames, clone)
	return len(b), nil
}

func (m *detPrpTestConn) SentCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.frames)
}

func (m *detPrpTestConn) Frames() [][]byte {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([][]byte, len(m.frames))
	for i, f := range m.frames {
		dup := make([]byte, len(f))
		copy(dup, f)
		out[i] = dup
	}
	return out
}

func (m *detPrpTestConn) Close() error                       { return nil }
func (m *detPrpTestConn) LocalAddr() net.Addr                { return &net.TCPAddr{} }
func (m *detPrpTestConn) RemoteAddr() net.Addr               { return &net.TCPAddr{} }
func (m *detPrpTestConn) SetDeadline(_ time.Time) error      { return nil }
func (m *detPrpTestConn) SetReadDeadline(_ time.Time) error  { return nil }
func (m *detPrpTestConn) SetWriteDeadline(_ time.Time) error { return nil }
func (m *detPrpTestConn) Read(_ []byte) (n int, err error)   { return 0, nil }

// capturingDetPrpMIOTYMessageRepo is a message store that stores no message.
type capturingDetPrpMIOTYMessageRepo struct{}

func (r *capturingDetPrpMIOTYMessageRepo) CreateULDataMessage(_ context.Context, _ *mioty.ULDataMessage) error {
	return nil
}

func (r *capturingDetPrpMIOTYMessageRepo) CreateDetachMessage(_ context.Context, _ *mioty.DetachMessage, _ map[string]interface{}) error {
	return nil
}

func (r *capturingDetPrpMIOTYMessageRepo) GetULDataMessage(_ context.Context, _ string, _ int64) (*mioty.ULDataMessage, error) {
	return nil, nil
}

func (r *capturingDetPrpMIOTYMessageRepo) ListULDataMessages(_ context.Context, _ mioty.ULDataMessageFilter) ([]*mioty.ULDataMessage, int64, error) {
	return nil, 0, nil
}

func (r *capturingDetPrpMIOTYMessageRepo) UpdateULDataBaseStations(_ context.Context, _ int64, _ uint64, _ uint32, _ int64, _ []byte) error {
	return nil
}

func (r *capturingDetPrpMIOTYMessageRepo) GetMessageStatsByEndpoint(_ context.Context, _ uint64, _ int64) (*mioty.MessageStats, error) {
	return nil, nil
}

func (r *capturingDetPrpMIOTYMessageRepo) GetOverallStats(_ context.Context, _ int64) (*mioty.MessageStats, error) {
	return nil, nil
}

func (r *capturingDetPrpMIOTYMessageRepo) GetAnalyticsOverview(_ context.Context, _ int64, _, _ time.Time) (*mioty.AnalyticsOverviewStats, error) {
	return nil, nil
}

func (r *capturingDetPrpMIOTYMessageRepo) GetHourlyActivity(_ context.Context, _ int64, _, _ time.Time) ([]mioty.HourlyActivity, error) {
	return nil, nil
}

func (r *capturingDetPrpMIOTYMessageRepo) GetDailyActivity(_ context.Context, _ int64, _, _ time.Time) ([]mioty.DailyActivity, error) {
	return nil, nil
}

func (r *capturingDetPrpMIOTYMessageRepo) GetTopEndpointsByActivity(_ context.Context, _ int64, _, _ time.Time, _ int) ([]mioty.EndpointActivity, error) {
	return nil, nil
}

func (r *capturingDetPrpMIOTYMessageRepo) GetSignalQualityStats(_ context.Context, _ int64, _, _ time.Time) (*mioty.SignalQualityStats, error) {
	return nil, nil
}

func (r *capturingDetPrpMIOTYMessageRepo) GetBaseStationMessageStats(_ context.Context, _ int64, _ []byte, _, _ *time.Time) (*mioty.BaseStationMessageStats, error) {
	return nil, nil
}

func (r *capturingDetPrpMIOTYMessageRepo) GetMessageCountsByEndpoint(_ context.Context, _ int64, _, _ time.Time) (map[string]int64, error) {
	return nil, nil
}

func (r *capturingDetPrpMIOTYMessageRepo) GetMessageCountsByBaseStation(_ context.Context, _ int64, _, _ time.Time) (map[uint64]int64, error) {
	return nil, nil
}

func (r *capturingDetPrpMIOTYMessageRepo) GetWeeklyActivity(_ context.Context, _ int64, _, _ time.Time) ([]mioty.WeeklyActivity, error) {
	return nil, nil
}

func (r *capturingDetPrpMIOTYMessageRepo) GetMonthlyActivity(_ context.Context, _ int64, _, _ time.Time) ([]mioty.MonthlyActivity, error) {
	return nil, nil
}

// detPrpTestEndpointRepo is a minimal endpoint repository. Every mutation method
// increments its own tally so rejected-propagate tests can assert zero state changes.
type detPrpTestEndpointRepo struct {
	endpoints map[uint64]*models.EndPoint

	getByEUICalls                    int
	createCalls                      int
	updateCalls                      int
	endpointUpdateCalls              int
	updateLastSeenCalls              int
	updateRadioMetricsCalls          int
	updateRadioMetricsSelectiveCalls int
	updateDetachMetricsCalls         int
	updateWithEUICalls               int
	deleteByTenantCalls              int
}

func (r *detPrpTestEndpointRepo) GetByEUI(_ context.Context, _ int64, eui []byte) (*models.EndPoint, error) {
	r.getByEUICalls++
	if len(eui) != 8 {
		return nil, storage.ErrNotFound
	}
	key := binary.BigEndian.Uint64(eui)
	if ep, ok := r.endpoints[key]; ok {
		return ep, nil
	}
	return nil, storage.ErrNotFound
}

func (r *detPrpTestEndpointRepo) Get(_ context.Context, eui models.EUI) (*models.EndPoint, error) {
	if ep, ok := r.endpoints[eui.ToUint64()]; ok {
		return ep, nil
	}
	return nil, storage.ErrNotFound
}

func (r *detPrpTestEndpointRepo) EndpointRegistrationUpdate(_ context.Context, _ int64, _ int64, _ models.EndpointRegistrationParams) error {
	r.endpointUpdateCalls++
	return nil
}

func (r *detPrpTestEndpointRepo) EndpointAttachmentStateUpdate(_ context.Context, _ int64, _ int64, _ models.EndpointAttachmentStateParams) error {
	r.endpointUpdateCalls++
	return nil
}

func (r *detPrpTestEndpointRepo) AttachmentStands(context.Context, int64, int64, *time.Time) (bool, error) {
	return true, nil
}

func (r *detPrpTestEndpointRepo) DetachmentStands(context.Context, uint64, *time.Time) (bool, error) {
	return true, nil
}

func (r *detPrpTestEndpointRepo) ConfirmStationAttachment(context.Context, models.StationConfirmation) (bool, error) {
	return true, nil
}

func (r *detPrpTestEndpointRepo) ForgetRemovedEndpoint(context.Context, int64, models.EUI) error {
	return nil
}

func (r *detPrpTestEndpointRepo) RecordStationMayHold(context.Context, models.StationMayHold) error {
	return nil
}

func (r *detPrpTestEndpointRepo) MarkAttachmentPropagated(context.Context, int64, int64, *time.Time, *uint64) error {
	return nil
}

func (r *detPrpTestEndpointRepo) EndpointDetachStateUpdate(_ context.Context, _ int64, _ int64, _ models.EndpointDetachStateParams) error {
	r.endpointUpdateCalls++
	return nil
}

func (r *detPrpTestEndpointRepo) TransitionEndpointStatus(context.Context, int64, int64, string) (bool, error) {
	return true, nil
}

func (r *detPrpTestEndpointRepo) RestateEndpointStatus(ctx context.Context, tenantID, endpointID int64, status string) (bool, error) {
	return r.TransitionEndpointStatus(ctx, tenantID, endpointID, status)
}

// Stub implementations for remaining EndpointRepository methods
func (r *detPrpTestEndpointRepo) Create(context.Context, *models.EndPoint) error {
	r.createCalls++
	return nil
}

func (r *detPrpTestEndpointRepo) GetByID(context.Context, int64, int64) (*models.EndPoint, error) {
	return nil, nil
}

func (r *detPrpTestEndpointRepo) CountByTenant(context.Context, int64) (int64, error) { return 0, nil }

func (r *detPrpTestEndpointRepo) ListByTenantPaginated(context.Context, int64, int, int) ([]*models.EndPoint, error) {
	return nil, nil
}

func (r *detPrpTestEndpointRepo) Update(context.Context, *models.EndPoint) error {
	r.updateCalls++
	return nil
}

func (r *detPrpTestEndpointRepo) UpdateLastSeen(context.Context, int64, models.EUI, uint32) error {
	r.updateLastSeenCalls++
	return nil
}

func (r *detPrpTestEndpointRepo) UpdateRadioMetricsSelective(context.Context, int64, models.EUI, models.RadioMetricsUpdate) error {
	r.updateRadioMetricsSelectiveCalls++
	return nil
}

func (r *detPrpTestEndpointRepo) GetPreferredBsEui(context.Context, int64, []byte) (*uint64, bool, error) {
	return nil, false, nil
}

func (r *detPrpTestEndpointRepo) RestartPacketCounter(context.Context, int64, int64) error {
	return nil
}

func (r *detPrpTestEndpointRepo) LockAttachCounter(context.Context, int64, int64) (*uint32, error) {
	return nil, nil
}

func (*detPrpTestEndpointRepo) ListStationCandidates(context.Context, int64, bool, int64, int) (models.EndpointPage, error) {
	return models.EndpointPage{}, nil
}

func (*detPrpTestEndpointRepo) StationAttachmentsOf(context.Context, int64, []int64) ([]models.StationAttachment, error) {
	return nil, nil
}

func (*detPrpTestEndpointRepo) StationStateKnown(context.Context, int64) (bool, error) {
	return false, nil
}

func (*detPrpTestEndpointRepo) StationRemovedEndpoints(context.Context, int64) ([]models.RemovedStationEndpoint, error) {
	return nil, nil
}

func (*detPrpTestEndpointRepo) MarkStationSynchronized(context.Context, int64) error {
	return nil
}

func (r *detPrpTestEndpointRepo) CreateWithStatus(ctx context.Context, ep *models.EndPoint, status string) error {
	ep.EpStatus = status
	return r.Create(ctx, ep)
}

func (r *detPrpTestEndpointRepo) DeleteByTenant(context.Context, int64, []byte) (int64, error) {
	r.deleteByTenantCalls++
	return 0, nil
}

func (r *detPrpTestEndpointRepo) UpdateWithEUI(_ context.Context, _ int64, _ []byte, ep *models.EndPoint) (*models.EndPoint, error) {
	r.updateWithEUICalls++
	return ep, nil
}

func (r *detPrpTestEndpointRepo) CheckEUIUnique(_ context.Context, _ []byte) error {
	return nil
}

// detPrpCapturingStorage implements interfaces.Storage
type detPrpCapturingStorage struct {
	miotyMessages *capturingDetPrpMIOTYMessageRepo
	endpointRepo  *detPrpTestEndpointRepo
	pendingOps    *detPrpCapturingPendingOps
}

func (s *detPrpCapturingStorage) MIOTYMessages() interfaces.MIOTYMessageRepository {
	return s.miotyMessages
}

func (s *detPrpCapturingStorage) EndPoints() interfaces.EndpointRepository {
	if s.endpointRepo == nil {
		return nil
	}
	return s.endpointRepo
}

func (s *detPrpCapturingStorage) EndPointSessions() interfaces.EndPointSessionRepository { return nil }

func (s *detPrpCapturingStorage) BaseStations() interfaces.BaseStationRepository { return nil }

func (s *detPrpCapturingStorage) BaseStationSessions() interfaces.BaseStationSessionRepository {
	return nil
}
func (s *detPrpCapturingStorage) DLRXStatus() interfaces.DLRXStatusRepository { return nil }

// detPrpCapturingPendingOps is a pending-operation store that keeps nothing.
type detPrpCapturingPendingOps struct{}

func (r *detPrpCapturingPendingOps) Create(_ context.Context, _ *models.PendingOperationRequest) error {
	return nil
}

func (r *detPrpCapturingPendingOps) CreateBatch(_ context.Context, _ []*models.PendingOperationRequest) error {
	return nil
}

func (r *detPrpCapturingPendingOps) DeleteBySessionAndOperation(_ context.Context, _ int64, _ int64) error {
	return nil
}

func (r *detPrpCapturingPendingOps) DeleteBySession(_ context.Context, _ int64) (int64, error) {
	return 0, nil
}

func (r *detPrpCapturingPendingOps) GetBySession(_ context.Context, _ int64) ([]*models.PendingOperation, error) {
	return nil, nil
}

func (s *detPrpCapturingStorage) MIOTYDownlinks() interfaces.MIOTYDownlinkRepository { return nil }
func (s *detPrpCapturingStorage) MIOTYBaseStationStatus() interfaces.MIOTYBaseStationStatusRepository {
	return nil
}
func (s *detPrpCapturingStorage) APIKeys() interfaces.APIKeyRepository             { return nil }
func (s *detPrpCapturingStorage) DeviceModels() interfaces.DeviceModelRepository   { return nil }
func (s *detPrpCapturingStorage) Blueprints() interfaces.BlueprintRepository       { return nil }
func (s *detPrpCapturingStorage) Organizations() interfaces.OrganizationRepository { return nil }
func (s *detPrpCapturingStorage) GetSqlxDB() *sqlx.DB                              { return nil }
func (s *detPrpCapturingStorage) SystemEvents() interfaces.SystemEventStore        { return nil }
func (s *detPrpCapturingStorage) SCACISessions() interfaces.SCACISessionRepository { return nil }
func (s *detPrpCapturingStorage) SCACIOperations() interfaces.SCACIOperationRepository {
	return nil
}

func (s *detPrpCapturingStorage) BeginTx(_ context.Context) (bssci.AttachTx, error) {
	return nil, nil
}
func (s *detPrpCapturingStorage) Ping(_ context.Context) error { return nil }
func (s *detPrpCapturingStorage) Close() error                 { return nil }

// detPrpCapturingEventStore captures CreateEvent calls
type detPrpCapturingEventStore struct {
	mu     sync.Mutex
	events []*models.SystemEvent
}

func (s *detPrpCapturingEventStore) CreateEvent(_ context.Context, event *models.SystemEvent) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.events = append(s.events, event)
	return nil
}

func (s *detPrpCapturingEventStore) GetEvents(_ context.Context, _ models.SystemEventFilter) ([]*models.SystemEvent, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	result := make([]*models.SystemEvent, len(s.events))
	copy(result, s.events)
	return result, nil
}

func (s *detPrpCapturingEventStore) CapturedEvents() []*models.SystemEvent {
	s.mu.Lock()
	defer s.mu.Unlock()
	result := make([]*models.SystemEvent, len(s.events))
	copy(result, s.events)
	return result
}

// Stub implementations for other SystemEventStore methods
func (s *detPrpCapturingEventStore) GetEventsFiltered(_ context.Context, _ models.SystemEventFilter) ([]*models.SystemEvent, error) {
	return nil, nil
}

func (s *detPrpCapturingEventStore) GetActiveAlerts(_ context.Context, _ models.AlertFilter) ([]*models.SystemEvent, error) {
	return nil, nil
}

func (s *detPrpCapturingEventStore) GetEventStats(_ context.Context, _ string, _ time.Time) (*models.SystemEventStats, error) {
	return nil, nil
}

func (s *detPrpCapturingEventStore) RecordSCACIError(_ context.Context, _ int64, _ int64, _ string, _ int64, _ int, _ string) error {
	return nil
}

func (s *detPrpCapturingEventStore) CountEvents(_ context.Context, _ models.SystemEventFilter) (int64, error) {
	return 0, nil
}

func (s *detPrpCapturingEventStore) CountActiveAlerts(_ context.Context, _ models.AlertFilter) (int64, error) {
	return 0, nil
}

// --- Integration Tests ---

// detPrpCompletionServer serves a station of the endpoint owner's tenant.
func detPrpCompletionServer(t *testing.T) (*bssci.Server, *bssci.Session, *detPrpCapturingEventStore, bssci.StatusService, *detPrpTestConn, *detPrpTestEndpointRepo) {
	t.Helper()
	const testTenantID = int64(100)
	endpointRepo := &detPrpTestEndpointRepo{endpoints: map[uint64]*models.EndPoint{}}
	storageImpl := &detPrpCapturingStorage{miotyMessages: &capturingDetPrpMIOTYMessageRepo{}, endpointRepo: endpointRepo}
	eventStore := &detPrpCapturingEventStore{}
	testLogger := logger.NewNop()
	sessionSvc, downlinkSvc, statusSvc, connectionSvc, broadcaster, queueSerializer, auditLogger, tenantResolver, _ := bssci.CreateTestServices(testLogger, eventStore)
	server := bssci.NewTestServer(testLogger, storageImpl, eventStore, testTenantID,
		sessionSvc, downlinkSvc, statusSvc, connectionSvc, broadcaster, queueSerializer, auditLogger, tenantResolver)
	mockConn := &detPrpTestConn{}
	session := &bssci.Session{
		ProtocolSessionState: bssci.ProtocolSessionState{
			ID:                "test-detprp-integration",
			BaseStationEUI:    0x0000000087654321,
			Encoding:          "msgpack",
			HandshakeComplete: true,
			ResolvedTenantID:  testTenantID,
			DbSessionID:       1,
		},
		Conn: mockConn,
	}
	server.RegisterSession(session)
	return server, session, eventStore, statusSvc, mockConn, endpointRepo
}

// detPrpAccepted is the station's detPrpRsp accepting the operation.
func detPrpAccepted(opID int64) (*bssci.Message, map[string]interface{}) {
	data := map[string]interface{}{"command": mioty.CmdDetachPropagateResponse, "opId": opID, "result": int64(0)}
	return &bssci.Message{Command: mioty.CmdDetachPropagateResponse, OpId: opID, Data: data}, data
}

// An accepted detPrp completes (BSSCI §5.9.3) and clears its recovery record;
// the detachment was recorded when it was decided, so completion stores no
// message row, rewrites no endpoint and raises no event.
func TestDetachPropagateCompletionIntegration_RecordsNothing(t *testing.T) {
	t.Parallel()

	const (
		testTenantID = int64(100)
		testOpId     = int64(-67890)
	)
	server, session, eventStore, statusSvc, mockConn, endpointRepo := detPrpCompletionServer(t)
	pendingOp := &bssci.PendingOperation{
		OperationType: mioty.CmdDetachPropagate,
		OperationID:   testOpId,
		CreatedAt:     time.Now(),
		Metadata: map[string]interface{}{
			models.EventDetailKeyEpEui: mioty.FormatEUI64(0x70B3D56770111505),
			"tenantId":                 float64(testTenantID),
		},
	}
	require.NoError(t, statusSvc.RecordPendingOperation(testutil.TestContextWithTenant(testTenantID), session, testOpId, pendingOp, session.DbSessionID))

	msg, data := detPrpAccepted(testOpId)
	require.NoError(t, server.CallHandleDetachPropagateResponse(session, msg, data))

	assert.NotEmpty(t, mockConn.Frames(), "the detPrpCmp is sent")
	remaining, err := statusSvc.GetPendingOperation(session, testOpId)
	assert.True(t, remaining == nil || err != nil, "the recovery record is cleared")
	assert.Zero(t, endpointRepo.endpointUpdateCalls, "no endpoint row is rewritten")
	assert.Empty(t, eventStore.CapturedEvents())
}

// A detPrpRsp that answers no detPrp in flight on the session, such as a
// repeated one, is not completed again and records nothing.
func TestDetachPropagateCompletionIntegration_NoPendingOp(t *testing.T) {
	t.Parallel()

	server, session, eventStore, _, mockConn, _ := detPrpCompletionServer(t)

	msg, data := detPrpAccepted(-99999)
	require.NoError(t, server.CallHandleDetachPropagateResponse(session, msg, data))

	assert.Empty(t, mockConn.Frames(), "no detPrpCmp answers a response to nothing in flight")
	assert.Empty(t, eventStore.CapturedEvents())
}

// An attPrpRsp carrying the opId of a detPrp in flight answers another
// operation type (BSSCI §5.2): accepted or rejected, it sends nothing, raises
// no event and leaves the detPrp's recovery record for its own answer.
func TestPropagateResponseOfAnotherTypeLeavesTheRecord(t *testing.T) {
	t.Parallel()

	const (
		testTenantID = int64(100)
		testOpId     = int64(-67891)
	)
	server, session, eventStore, statusSvc, mockConn, _ := detPrpCompletionServer(t)
	pendingOp := &bssci.PendingOperation{
		OperationType: mioty.CmdDetachPropagate,
		OperationID:   testOpId,
		CreatedAt:     time.Now(),
		Metadata: map[string]interface{}{
			models.EventDetailKeyEpEui: mioty.FormatEUI64(0x70B3D56770111505),
			"tenantId":                 float64(testTenantID),
		},
	}
	require.NoError(t, statusSvc.RecordPendingOperation(testutil.TestContextWithTenant(testTenantID), session, testOpId, pendingOp, session.DbSessionID))

	for _, result := range []int64{0, 1} {
		data := map[string]interface{}{"command": mioty.CmdAttachPropagateResponse, "opId": testOpId, "result": result}
		msg := &bssci.Message{Command: mioty.CmdAttachPropagateResponse, OpId: testOpId, Data: data}
		require.NoError(t, server.CallHandleAttachPropagateResponse(session, msg, data))
	}

	assert.Empty(t, mockConn.Frames(), "neither answer is completed or refused")
	assert.Empty(t, eventStore.CapturedEvents(), "neither answer raises an event")
	kept, err := statusSvc.GetPendingOperation(session, testOpId)
	require.NoError(t, err)
	require.NotNil(t, kept, "the detPrp's recovery record is kept")
	assert.Equal(t, mioty.CmdDetachPropagate, kept.OperationType)
}

// TestHandleDetachPropagateResponse_Rejected verifies that when detPrpRsp arrives
// with a non-zero result, handlePropagateResponseFailure emits the cataloged event
// type (EventTypeEndpointDetachFailed) and uses TitleDetachPropagateFailedForEndpointOnBS
// rather than the pre-Fix-A pendingOp-dependent fallback strings.
func TestHandleDetachPropagateResponse_Rejected(t *testing.T) {
	t.Parallel()

	const (
		testTenantID = int64(100)
		testOpId     = int64(-12345)
		testEpEui    = uint64(0x12345678)
		testBsEui    = uint64(0x1122334455667788)
		rejectCode   = 42
	)

	msgRepo := &capturingDetPrpMIOTYMessageRepo{}
	endpointRepo := &detPrpTestEndpointRepo{
		endpoints: map[uint64]*models.EndPoint{testEpEui: {ID: 1, TenantID: testTenantID}},
	}
	pendingOps := &detPrpCapturingPendingOps{}
	storageImpl := &detPrpCapturingStorage{
		miotyMessages: msgRepo,
		endpointRepo:  endpointRepo,
		pendingOps:    pendingOps,
	}
	eventStore := &detPrpCapturingEventStore{}
	testLogger := logger.NewNop()
	sessionSvc, downlinkSvc, statusSvc, connectionSvc, broadcaster, queueSerializer, auditLogger, tenantResolver, _ := bssci.CreateTestServices(testLogger, eventStore)
	server := bssci.NewTestServer(testLogger, storageImpl, eventStore, testTenantID,
		sessionSvc, downlinkSvc, statusSvc, connectionSvc, broadcaster, queueSerializer, auditLogger, tenantResolver)

	mockConn := &detPrpTestConn{}
	session := &bssci.Session{
		ProtocolSessionState: bssci.ProtocolSessionState{
			ID:                "test-detprp-rejected",
			BaseStationEUI:    testBsEui,
			Encoding:          "msgpack",
			HandshakeComplete: true,
			ResolvedTenantID:  testTenantID,
			DbSessionID:       1,
		},
		Conn: mockConn,
	}
	server.RegisterSession(session)

	pendingOp := &bssci.PendingOperation{
		OperationType: mioty.CmdDetachPropagate,
		OperationID:   testOpId,
		CreatedAt:     time.Now(),
		Metadata: map[string]interface{}{
			"endpointEUI": float64(testEpEui),
			"tenantId":    float64(testTenantID),
		},
	}
	require.NoError(t, statusSvc.RecordPendingOperation(testutil.TestContextWithTenant(testTenantID), session, testOpId, pendingOp, session.DbSessionID))

	data := map[string]interface{}{
		"command": mioty.CmdDetachPropagateResponse,
		"opId":    testOpId,
		"result":  int64(rejectCode),
	}
	msg := &bssci.Message{
		Command: mioty.CmdDetachPropagateResponse,
		OpId:    testOpId,
		Data:    data,
	}

	require.NoError(t, server.CallHandleDetachPropagateResponse(session, msg, data),
		"failure path must keep session alive (handler returns nil after sendError)")

	// Wire response: sendMessage writes the header and msgpack payload as one frame.
	frames := mockConn.Frames()
	require.GreaterOrEqual(t, len(frames), 1, "sendMessage must write the frame")
	require.Greater(t, len(frames[0]), mioty.FrameHeaderSize, "frame carries the 8-byte magic, 4-byte length and payload")
	assert.Equal(t, mioty.MIOTYFrameIdentifier[:], frames[0][:8], "frame starts with the BSSCI identifier")

	var wireResp map[string]interface{}
	require.NoError(t, msgpack.Unmarshal(frames[0][mioty.FrameHeaderSize:], &wireResp), "payload must be msgpack-decodable")
	assert.Equal(t, mioty.CmdError, wireResp["command"], "rejected propagate must reply with mioty.CmdError")
	assert.Equal(t, testOpId, testInt64(t, wireResp["opId"]), "response opId must echo the request")
	assert.Equal(t, int64(bssci.POSIX_EPROTO), testInt64(t, wireResp["code"]), "POSIX code must be EPROTO per BSSCI-R1-2.1-01")
	assert.Equal(t, wireMsgDetachPropagateFailed, wireResp["message"],
		"wire message must be the cataloged detach-propagate failure text")

	// The rejection resolves the operation (BSSCI §5.17): its recovery record is removed, not kept as failed.
	remaining, err := statusSvc.GetPendingOperation(session, testOpId)
	assert.True(t, err != nil || remaining == nil, "a rejected propagate leaves no recovery record")

	// Event creation: both endpoint- and BS-scoped events, cataloged event type + title.
	captured := eventStore.CapturedEvents()
	require.GreaterOrEqual(t, len(captured), 2, "expected endpoint + base-station failure events")
	var endpointEvt, baseStationEvt *models.SystemEvent
	for _, evt := range captured {
		if evt.EventType != bssci.EventTypeEndpointDetachFailed {
			continue
		}
		if evt.SourceType == mioty.SourceTypeEndpoint && endpointEvt == nil {
			endpointEvt = evt
		}
		if evt.SourceType == mioty.SourceTypeBaseStation && baseStationEvt == nil {
			baseStationEvt = evt
		}
	}
	require.NotNil(t, endpointEvt, "endpoint-scoped failure event missing")
	require.NotNil(t, baseStationEvt, "base-station-scoped failure event missing")

	epStr := mioty.FormatEUI64(testEpEui)
	bsStr := mioty.FormatEUI64(testBsEui)
	assert.Equal(t, fmt.Sprintf(bssci.TitleDetachPropagateFailedForEndpointOnBS, epStr, bsStr), endpointEvt.Title,
		"endpoint event title must match cataloged TitleDetachPropagateFailedForEndpointOnBS format")
	assert.Equal(t, epStr, endpointEvt.SourceName, "endpoint SourceName must be the EUI")
	assert.Equal(t, bsStr, baseStationEvt.SourceName, "base-station SourceName must be the BS EUI")

	// Endpoint must not be mutated on the rejected path.
	assert.Equal(t, 0, endpointRepo.createCalls, "no Create on rejected propagate")
	assert.Equal(t, 0, endpointRepo.updateCalls, "no Update on rejected propagate")
	assert.Equal(t, 0, endpointRepo.endpointUpdateCalls, "no endpoint field update on rejected propagate")
	assert.Equal(t, 0, endpointRepo.updateLastSeenCalls, "no UpdateLastSeen on rejected propagate")
	assert.Equal(t, 0, endpointRepo.updateRadioMetricsCalls, "no UpdateRadioMetrics on rejected propagate")
	assert.Equal(t, 0, endpointRepo.updateRadioMetricsSelectiveCalls, "no UpdateRadioMetricsSelective on rejected propagate")
	assert.Equal(t, 0, endpointRepo.updateDetachMetricsCalls, "no UpdateDetachMetrics on rejected propagate")
	assert.Equal(t, 0, endpointRepo.updateWithEUICalls, "no UpdateWithEUI on rejected propagate")
	assert.Equal(t, 0, endpointRepo.deleteByTenantCalls, "no DeleteByTenant on rejected propagate")
}

// testInt64 coerces any numeric value decoded from msgpack/JSON to int64.
// MessagePack picks the narrowest integer type that fits; JSON decodes numbers
// as float64. Tests assert through this helper to stay deterministic.
func testInt64(t *testing.T, v interface{}) int64 {
	t.Helper()
	switch n := v.(type) {
	case int:
		return int64(n)
	case int8:
		return int64(n)
	case int16:
		return int64(n)
	case int32:
		return int64(n)
	case int64:
		return n
	case uint:
		return int64(n)
	case uint8:
		return int64(n)
	case uint16:
		return int64(n)
	case uint32:
		return int64(n)
	case uint64:
		return int64(n)
	case float32:
		return int64(n)
	case float64:
		return int64(n)
	default:
		t.Fatalf("not a numeric type: %T (%v)", v, v)
		return 0
	}
}

// detPrpFailingWriteConn returns a hard write error so that sendMessage fails.
type detPrpFailingWriteConn struct {
	detPrpTestConn
}

func (c *detPrpFailingWriteConn) Write(_ []byte) (int, error) {
	return 0, errors.New(errFmtSimulatedWriteFailure)
}

// TestSendDetachPropagateComplete_SendFailure exercises the path where the
// three-way handshake completion message fails to send. The handler must propagate
// the sendMessage error to its caller after logging LogBSSCIFailedToSendDetachPropagateComplete.
func TestSendDetachPropagateComplete_SendFailure(t *testing.T) {
	t.Parallel()

	const (
		testTenantID = int64(100)
		testOpId     = int64(-67890)
		testEpEui    = uint64(0x12345678)
		testBsEui    = uint64(0x1122334455667788)
	)

	msgRepo := &capturingDetPrpMIOTYMessageRepo{}
	endpointRepo := &detPrpTestEndpointRepo{
		endpoints: map[uint64]*models.EndPoint{testEpEui: {ID: 1, EUI: models.EUI{0x00, 0x00, 0x00, 0x00, 0x12, 0x34, 0x56, 0x78}, TenantID: testTenantID}},
	}
	pendingOps := &detPrpCapturingPendingOps{}
	storageImpl := &detPrpCapturingStorage{miotyMessages: msgRepo, endpointRepo: endpointRepo, pendingOps: pendingOps}
	eventStore := &detPrpCapturingEventStore{}

	// Recording logger so the test can assert the failure log token.
	recorded := bsscitest.NewRecordingLogger()
	testLogger := recorded

	sessionSvc, downlinkSvc, statusSvc, connectionSvc, broadcaster, queueSerializer, auditLogger, tenantResolver, _ := bssci.CreateTestServices(testLogger, eventStore)
	server := bssci.NewTestServer(testLogger, storageImpl, eventStore, testTenantID,
		sessionSvc, downlinkSvc, statusSvc, connectionSvc, broadcaster, queueSerializer, auditLogger, tenantResolver)

	mockConn := &detPrpFailingWriteConn{}
	session := &bssci.Session{
		ProtocolSessionState: bssci.ProtocolSessionState{
			ID:                "test-detprp-send-failure",
			BaseStationEUI:    testBsEui,
			Encoding:          "msgpack",
			HandshakeComplete: true,
			ResolvedTenantID:  testTenantID,
			DbSessionID:       1,
		},
		Conn: mockConn,
	}
	server.RegisterSession(session)

	pendingOp := &bssci.PendingOperation{
		OperationType: mioty.CmdDetachPropagate,
		OperationID:   testOpId,
		CreatedAt:     time.Now(),
		Metadata: map[string]interface{}{
			"endpointEUI": float64(testEpEui),
			"tenantId":    float64(testTenantID),
		},
	}
	require.NoError(t, statusSvc.RecordPendingOperation(testutil.TestContextWithTenant(testTenantID), session, testOpId, pendingOp, session.DbSessionID))

	data := map[string]interface{}{
		"command": mioty.CmdDetachPropagateResponse,
		"opId":    testOpId,
		"result":  int64(0),
	}
	msg := &bssci.Message{
		Command: mioty.CmdDetachPropagateResponse,
		OpId:    testOpId,
		Data:    data,
	}

	err := server.CallHandleDetachPropagateResponse(session, msg, data)
	require.Error(t, err, "send-complete failure must propagate as a returned error")
	assert.Contains(t, err.Error(), "simulated write failure", "the underlying connection error must be surfaced")

	// Log assertion: the handler must emit LogBSSCIFailedToSendDetachPropagateComplete at error level.
	var found bool
	for _, entry := range recorded.AllAtLeast("DEBUG") {
		if entry.Level == "ERROR" && entry.Message == bssci.LogBSSCIFailedToSendDetachPropagateComplete {
			found = true
			break
		}
	}
	assert.True(t, found, "expected error-level log %q to be emitted", bssci.LogBSSCIFailedToSendDetachPropagateComplete)
}

// Error format strings shared by this package's failure paths; verbs are filled at the point of failure.
const (
	// wireMsgDetachPropagateFailed is the exact catalog text the rejected detachPrp carries on the wire.
	wireMsgDetachPropagateFailed = "Detach propagate failed"
	errFmtSimulatedWriteFailure  = "simulated write failure"
)

func (*detPrpTestEndpointRepo) MarkApplicationKeyNeedsNew(context.Context, int64, int64) error {
	return nil
}

func (*detPrpTestEndpointRepo) EraseApplicationKey(context.Context, int64, int64) error { return nil }

func (*detPrpTestEndpointRepo) AdvanceSession(context.Context, int64, int64) (int64, error) {
	return 0, nil
}

func (*detPrpTestEndpointRepo) MarkFirstReading(context.Context, int64, int64, int64, time.Time) (bool, error) {
	return false, nil
}
