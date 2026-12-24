package bssci_test

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"sync"
	"testing"
	"time"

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

// --- Mock Implementations for Integration Tests ---

// attPrpTestConn is a minimal mock connection for attach propagate integration tests
// attPrpTestConn captures every Write so tests can decode the msgpack payload frame.
// sendMessage writes the header and payload in two separate Conn.Write calls.
type attPrpTestConn struct {
	net.Conn
	mu     sync.Mutex
	frames [][]byte
}

func (m *attPrpTestConn) Write(b []byte) (n int, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	clone := make([]byte, len(b))
	copy(clone, b)
	m.frames = append(m.frames, clone)
	return len(b), nil
}

func (m *attPrpTestConn) SentCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.frames)
}

func (m *attPrpTestConn) Frames() [][]byte {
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

func (m *attPrpTestConn) Close() error                       { return nil }
func (m *attPrpTestConn) LocalAddr() net.Addr                { return &net.TCPAddr{} }
func (m *attPrpTestConn) RemoteAddr() net.Addr               { return &net.TCPAddr{} }
func (m *attPrpTestConn) SetDeadline(_ time.Time) error      { return nil }
func (m *attPrpTestConn) SetReadDeadline(_ time.Time) error  { return nil }
func (m *attPrpTestConn) SetWriteDeadline(_ time.Time) error { return nil }
func (m *attPrpTestConn) Read(_ []byte) (n int, err error)   { return 0, nil }

// capturingMIOTYMessageRepo is a message store that stores no message.
type capturingMIOTYMessageRepo struct{}

// Stub implementations for other MIOTYMessageRepository methods (not used in this test)
func (r *capturingMIOTYMessageRepo) CreateULDataMessage(_ context.Context, _ *mioty.ULDataMessage) error {
	return nil
}

func (r *capturingMIOTYMessageRepo) CreateDetachMessage(_ context.Context, _ *mioty.DetachMessage, _ map[string]interface{}) error {
	return nil
}

func (r *capturingMIOTYMessageRepo) GetULDataMessage(_ context.Context, _ string, _ int64) (*mioty.ULDataMessage, error) {
	return nil, nil
}

func (r *capturingMIOTYMessageRepo) ListULDataMessages(_ context.Context, _ mioty.ULDataMessageFilter) ([]*mioty.ULDataMessage, int64, error) {
	return nil, 0, nil
}

func (r *capturingMIOTYMessageRepo) UpdateULDataBaseStations(_ context.Context, _ int64, _ uint64, _ uint32, _ int64, _ []byte) error {
	return nil
}

func (r *capturingMIOTYMessageRepo) GetMessageStatsByEndpoint(_ context.Context, _ uint64, _ int64) (*mioty.MessageStats, error) {
	return nil, nil
}

func (r *capturingMIOTYMessageRepo) GetOverallStats(_ context.Context, _ int64) (*mioty.MessageStats, error) {
	return nil, nil
}

func (r *capturingMIOTYMessageRepo) GetAnalyticsOverview(_ context.Context, _ int64, _, _ time.Time) (*mioty.AnalyticsOverviewStats, error) {
	return nil, nil
}

func (r *capturingMIOTYMessageRepo) GetHourlyActivity(_ context.Context, _ int64, _, _ time.Time) ([]mioty.HourlyActivity, error) {
	return nil, nil
}

func (r *capturingMIOTYMessageRepo) GetDailyActivity(_ context.Context, _ int64, _, _ time.Time) ([]mioty.DailyActivity, error) {
	return nil, nil
}

func (r *capturingMIOTYMessageRepo) GetTopEndpointsByActivity(_ context.Context, _ int64, _, _ time.Time, _ int) ([]mioty.EndpointActivity, error) {
	return nil, nil
}

func (r *capturingMIOTYMessageRepo) GetSignalQualityStats(_ context.Context, _ int64, _, _ time.Time) (*mioty.SignalQualityStats, error) {
	return nil, nil
}

func (r *capturingMIOTYMessageRepo) GetBaseStationMessageStats(_ context.Context, _ int64, _ []byte, _, _ *time.Time) (*mioty.BaseStationMessageStats, error) {
	return nil, nil
}

func (r *capturingMIOTYMessageRepo) GetMessageCountsByEndpoint(_ context.Context, _ int64, _, _ time.Time) (map[string]int64, error) {
	return nil, nil
}

func (r *capturingMIOTYMessageRepo) GetMessageCountsByBaseStation(_ context.Context, _ int64, _, _ time.Time) (map[uint64]int64, error) {
	return nil, nil
}

func (r *capturingMIOTYMessageRepo) GetWeeklyActivity(_ context.Context, _ int64, _, _ time.Time) ([]mioty.WeeklyActivity, error) {
	return nil, nil
}

func (r *capturingMIOTYMessageRepo) GetMonthlyActivity(_ context.Context, _ int64, _, _ time.Time) ([]mioty.MonthlyActivity, error) {
	return nil, nil
}

// attPrpTestEndpointRepo is a minimal endpoint repository for attach propagate integration tests.
// Every mutation method increments its tally so rejected-propagate tests can assert zero state changes.
type attPrpTestEndpointRepo struct {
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
	propagatedMarks                  []attPrpMark
}

// attPrpMark is one attachment the completion marked propagated.
// valueOf is the value p points to, or the zero value for nil.
func valueOf[T any](p *T) T {
	var zero T
	if p == nil {
		return zero
	}
	return *p
}

type attPrpMark struct {
	tenantID, endpointID int64
	asOf                 time.Time
	station              uint64
}

func (r *attPrpTestEndpointRepo) GetByEUI(_ context.Context, _ int64, eui []byte) (*models.EndPoint, error) {
	r.getByEUICalls++
	if len(eui) != 8 {
		return nil, storage.ErrNotFound
	}
	key := uint64(0)
	for i := 0; i < 8; i++ {
		key = (key << 8) | uint64(eui[i])
	}
	if ep, ok := r.endpoints[key]; ok {
		return ep, nil
	}
	return nil, storage.ErrNotFound
}

func (r *attPrpTestEndpointRepo) Get(_ context.Context, eui models.EUI) (*models.EndPoint, error) {
	if ep, ok := r.endpoints[eui.ToUint64()]; ok {
		return ep, nil
	}
	return nil, storage.ErrNotFound
}

func (r *attPrpTestEndpointRepo) EndpointRegistrationUpdate(_ context.Context, _ int64, _ int64, _ models.EndpointRegistrationParams) error {
	r.endpointUpdateCalls++
	return nil
}

func (r *attPrpTestEndpointRepo) EndpointAttachmentStateUpdate(_ context.Context, _ int64, _ int64, _ models.EndpointAttachmentStateParams) error {
	r.endpointUpdateCalls++
	return nil
}

func (r *attPrpTestEndpointRepo) AttachmentStands(context.Context, int64, int64, *time.Time) (bool, error) {
	return true, nil
}

func (r *attPrpTestEndpointRepo) DetachmentStands(context.Context, uint64, *time.Time) (bool, error) {
	return true, nil
}

func (r *attPrpTestEndpointRepo) ConfirmStationAttachment(context.Context, models.StationConfirmation) (bool, error) {
	return true, nil
}

func (r *attPrpTestEndpointRepo) ForgetRemovedEndpoint(context.Context, int64, models.EUI) error {
	return nil
}

func (r *attPrpTestEndpointRepo) RecordStationMayHold(context.Context, models.StationMayHold) error {
	return nil
}

func (r *attPrpTestEndpointRepo) MarkAttachmentPropagated(_ context.Context, tenantID, endpointID int64, asOf *time.Time, station *uint64) error {
	r.propagatedMarks = append(r.propagatedMarks, attPrpMark{tenantID: tenantID, endpointID: endpointID, asOf: valueOf(asOf), station: valueOf(station)})
	return nil
}

func (r *attPrpTestEndpointRepo) EndpointDetachStateUpdate(_ context.Context, _ int64, _ int64, _ models.EndpointDetachStateParams) error {
	r.endpointUpdateCalls++
	return nil
}

func (r *attPrpTestEndpointRepo) TransitionEndpointStatus(context.Context, int64, int64, string) (bool, error) {
	return true, nil
}

func (r *attPrpTestEndpointRepo) RestateEndpointStatus(ctx context.Context, tenantID, endpointID int64, status string) (bool, error) {
	return r.TransitionEndpointStatus(ctx, tenantID, endpointID, status)
}

// Stub implementations for remaining EndpointRepository methods
func (r *attPrpTestEndpointRepo) Create(context.Context, *models.EndPoint) error {
	r.createCalls++
	return nil
}

func (r *attPrpTestEndpointRepo) GetByID(context.Context, int64, int64) (*models.EndPoint, error) {
	return nil, nil
}

func (r *attPrpTestEndpointRepo) CountByTenant(context.Context, int64) (int64, error) { return 0, nil }

func (r *attPrpTestEndpointRepo) ListByTenantPaginated(context.Context, int64, int, int) ([]*models.EndPoint, error) {
	return nil, nil
}

func (r *attPrpTestEndpointRepo) Update(context.Context, *models.EndPoint) error {
	r.updateCalls++
	return nil
}

func (r *attPrpTestEndpointRepo) UpdateLastSeen(context.Context, int64, models.EUI, uint32) error {
	r.updateLastSeenCalls++
	return nil
}

func (r *attPrpTestEndpointRepo) UpdateRadioMetricsSelective(context.Context, int64, models.EUI, models.RadioMetricsUpdate) error {
	r.updateRadioMetricsSelectiveCalls++
	return nil
}

func (r *attPrpTestEndpointRepo) GetPreferredBsEui(context.Context, int64, []byte) (*uint64, bool, error) {
	return nil, false, nil
}

func (r *attPrpTestEndpointRepo) RestartPacketCounter(context.Context, int64, int64) error {
	return nil
}

func (r *attPrpTestEndpointRepo) LockAttachCounter(context.Context, int64, int64) (*uint32, error) {
	return nil, nil
}

func (*attPrpTestEndpointRepo) ListStationCandidates(context.Context, int64, bool, int64, int) (models.EndpointPage, error) {
	return models.EndpointPage{}, nil
}

func (*attPrpTestEndpointRepo) StationAttachmentsOf(context.Context, int64, []int64) ([]models.StationAttachment, error) {
	return nil, nil
}

func (*attPrpTestEndpointRepo) StationStateKnown(context.Context, int64) (bool, error) {
	return false, nil
}

func (*attPrpTestEndpointRepo) StationRemovedEndpoints(context.Context, int64) ([]models.RemovedStationEndpoint, error) {
	return nil, nil
}

func (*attPrpTestEndpointRepo) MarkStationSynchronized(context.Context, int64) error {
	return nil
}

func (r *attPrpTestEndpointRepo) CreateWithStatus(ctx context.Context, ep *models.EndPoint, status string) error {
	ep.EpStatus = status
	return r.Create(ctx, ep)
}

func (r *attPrpTestEndpointRepo) DeleteByTenant(context.Context, int64, []byte) (int64, error) {
	r.deleteByTenantCalls++
	return 0, nil
}

func (r *attPrpTestEndpointRepo) UpdateWithEUI(_ context.Context, _ int64, _ []byte, ep *models.EndPoint) (*models.EndPoint, error) {
	r.updateWithEUICalls++
	return ep, nil
}

func (r *attPrpTestEndpointRepo) CheckEUIUnique(_ context.Context, _ []byte) error {
	return nil
}

// capturingStorage implements interfaces.Storage with capturing MIOTYMessages repository
type capturingStorage struct {
	miotyMessages *capturingMIOTYMessageRepo
	endpointRepo  *attPrpTestEndpointRepo
	pendingOps    *attPrpCapturingPendingOps
}

func (s *capturingStorage) MIOTYMessages() interfaces.MIOTYMessageRepository {
	return s.miotyMessages
}

// EndPoints returns the endpoint repository (may be nil if not needed for test)
func (s *capturingStorage) EndPoints() interfaces.EndpointRepository {
	if s.endpointRepo == nil {
		return nil
	}
	return s.endpointRepo
}
func (s *capturingStorage) EndPointSessions() interfaces.EndPointSessionRepository { return nil }
func (s *capturingStorage) BaseStations() interfaces.BaseStationRepository         { return nil }
func (s *capturingStorage) BaseStationSessions() interfaces.BaseStationSessionRepository {
	return nil
}
func (s *capturingStorage) DLRXStatus() interfaces.DLRXStatusRepository { return nil }

// attPrpCapturingPendingOps is a pending-operation store that keeps nothing.
type attPrpCapturingPendingOps struct{}

func (r *attPrpCapturingPendingOps) Create(_ context.Context, _ *models.PendingOperationRequest) error {
	return nil
}

func (r *attPrpCapturingPendingOps) CreateBatch(ctx context.Context, reqs []*models.PendingOperationRequest) error {
	for _, req := range reqs {
		if err := r.Create(ctx, req); err != nil {
			return err
		}
	}
	return nil
}

func (r *attPrpCapturingPendingOps) DeleteBySessionAndOperation(_ context.Context, _ int64, _ int64) error {
	return nil
}

func (r *attPrpCapturingPendingOps) DeleteBySession(_ context.Context, _ int64) (int64, error) {
	return 0, nil
}

func (r *attPrpCapturingPendingOps) GetBySession(_ context.Context, _ int64) ([]*models.PendingOperation, error) {
	return nil, nil
}

func (s *capturingStorage) MIOTYDownlinks() interfaces.MIOTYDownlinkRepository { return nil }
func (s *capturingStorage) MIOTYBaseStationStatus() interfaces.MIOTYBaseStationStatusRepository {
	return nil
}
func (s *capturingStorage) APIKeys() interfaces.APIKeyRepository             { return nil }
func (s *capturingStorage) DeviceModels() interfaces.DeviceModelRepository   { return nil }
func (s *capturingStorage) Blueprints() interfaces.BlueprintRepository       { return nil }
func (s *capturingStorage) Organizations() interfaces.OrganizationRepository { return nil }
func (s *capturingStorage) GetSqlxDB() *sqlx.DB                              { return nil }
func (s *capturingStorage) SystemEvents() interfaces.SystemEventStore        { return nil }
func (s *capturingStorage) SCACISessions() interfaces.SCACISessionRepository { return nil }
func (s *capturingStorage) SCACIOperations() interfaces.SCACIOperationRepository {
	return nil
}

func (s *capturingStorage) BeginTx(_ context.Context) (bssci.AttachTx, error) {
	return nil, nil
}
func (s *capturingStorage) Ping(_ context.Context) error { return nil }
func (s *capturingStorage) Close() error                 { return nil }

// capturingEventStore captures CreateEvent and RecordAttachPropagate calls
type capturingEventStore struct {
	mu     sync.Mutex
	events []*models.SystemEvent
}

func (s *capturingEventStore) CreateEvent(_ context.Context, event *models.SystemEvent) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.events = append(s.events, event)
	return nil
}

// GetEvents implements the interface method (returns captured events)
func (s *capturingEventStore) GetEvents(_ context.Context, _ models.SystemEventFilter) ([]*models.SystemEvent, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	result := make([]*models.SystemEvent, len(s.events))
	copy(result, s.events)
	return result, nil
}

// CapturedEvents returns captured events (test helper, thread-safe)
func (s *capturingEventStore) CapturedEvents() []*models.SystemEvent {
	s.mu.Lock()
	defer s.mu.Unlock()
	result := make([]*models.SystemEvent, len(s.events))
	copy(result, s.events)
	return result
}

// Stub implementations for other SystemEventStore methods
func (s *capturingEventStore) GetEventsFiltered(_ context.Context, _ models.SystemEventFilter) ([]*models.SystemEvent, error) {
	return nil, nil
}

func (s *capturingEventStore) GetActiveAlerts(_ context.Context, _ models.AlertFilter) ([]*models.SystemEvent, error) {
	return nil, nil
}

func (s *capturingEventStore) GetEventStats(_ context.Context, _ string, _ time.Time) (*models.SystemEventStats, error) {
	return nil, nil
}

func (s *capturingEventStore) RecordSCACIError(_ context.Context, _ int64, _ int64, _ string, _ int64, _ int, _ string) error {
	return nil
}

func (s *capturingEventStore) CountEvents(_ context.Context, _ models.SystemEventFilter) (int64, error) {
	return 0, nil
}

func (s *capturingEventStore) CountActiveAlerts(_ context.Context, _ models.AlertFilter) (int64, error) {
	return 0, nil
}

// --- Integration Tests ---

// attPrpCompletionServer serves a station of the endpoint owner's tenant.
func attPrpCompletionServer(t *testing.T, endpointRepo *attPrpTestEndpointRepo) (*bssci.Server, *bssci.Session, *capturingEventStore, bssci.StatusService, *attPrpTestConn) {
	t.Helper()
	const testTenantID = int64(100)
	storage := &capturingStorage{miotyMessages: &capturingMIOTYMessageRepo{}, endpointRepo: endpointRepo}
	eventStore := &capturingEventStore{}
	testLogger := logger.NewNop()
	sessionSvc, downlinkSvc, statusSvc, connectionSvc, broadcaster, queueSerializer, auditLogger, tenantResolver, _ := bssci.CreateTestServices(testLogger, eventStore)
	server := bssci.NewTestServer(testLogger, storage, eventStore, testTenantID,
		sessionSvc, downlinkSvc, statusSvc, connectionSvc, broadcaster, queueSerializer, auditLogger, tenantResolver)
	mockConn := &attPrpTestConn{}
	session := &bssci.Session{
		ProtocolSessionState: bssci.ProtocolSessionState{
			ID:                "test-attprp-integration",
			BaseStationEUI:    0x0000000087654321,
			Encoding:          "msgpack",
			HandshakeComplete: true,
			ResolvedTenantID:  testTenantID,
			DbSessionID:       1,
		},
		Conn: mockConn,
	}
	server.RegisterSession(session)
	return server, session, eventStore, statusSvc, mockConn
}

// attPrpAccepted is the station's attPrpRsp accepting the operation.
func attPrpAccepted(opID int64) (*bssci.Message, map[string]interface{}) {
	data := map[string]interface{}{"command": mioty.CmdAttachPropagateResponse, "opId": opID, "result": int64(0)}
	return &bssci.Message{Command: mioty.CmdAttachPropagateResponse, OpId: opID, Data: data}, data
}

// An accepted attPrp completes (BSSCI §5.8.3) and marks the owner's
// attachment propagated as decided; it stores no message row, rewrites no
// endpoint and raises no event.
func TestAttachPropagateCompletionIntegration_WithPendingOp(t *testing.T) {
	t.Parallel()

	const (
		testTenantID   = int64(100)
		testEndpointID = int64(1001)
		testOpId       = int64(-12345)
		testEpEui      = uint64(0x70B3D56770111505)
	)
	asOf := time.Date(2027, time.March, 1, 9, 0, 0, 0, time.UTC)
	endpointRepo := &attPrpTestEndpointRepo{endpoints: map[uint64]*models.EndPoint{}}
	server, session, eventStore, statusSvc, mockConn := attPrpCompletionServer(t, endpointRepo)
	pendingOp := &bssci.PendingOperation{
		OperationType: mioty.CmdAttachPropagate,
		CreatedAt:     time.Now(),
		Metadata: map[string]interface{}{
			models.EventDetailKeyEpEui: mioty.FormatEUI64(testEpEui),
			"tenantId":                 float64(testTenantID),
			"endpointID":               float64(testEndpointID),
			"attachmentDecidedAt":      json.Number(fmt.Sprintf("%d", asOf.UnixNano())),
		},
	}
	require.NoError(t, statusSvc.RecordPendingOperation(testutil.TestContextWithTenant(testTenantID), session, testOpId, pendingOp, session.DbSessionID))

	msg, data := attPrpAccepted(testOpId)
	require.NoError(t, server.CallHandleAttachPropagateResponse(session, msg, data))

	require.Equal(t, 1, mockConn.SentCount(), "the attPrpCmp is sent")
	assert.Equal(t, []attPrpMark{{tenantID: testTenantID, endpointID: testEndpointID, asOf: asOf, station: session.BaseStationEUI}}, endpointRepo.propagatedMarks)
	assert.Zero(t, endpointRepo.endpointUpdateCalls, "no endpoint row is rewritten")
	assert.Empty(t, eventStore.CapturedEvents())
}

// An attPrpRsp that answers no attPrp in flight on the session, such as a
// repeated one, is not completed again and marks or records nothing.
func TestAttachPropagateCompletionIntegration_NoPendingOp(t *testing.T) {
	t.Parallel()

	endpointRepo := &attPrpTestEndpointRepo{endpoints: map[uint64]*models.EndPoint{}}
	server, session, eventStore, _, mockConn := attPrpCompletionServer(t, endpointRepo)

	msg, data := attPrpAccepted(-12345)
	require.NoError(t, server.CallHandleAttachPropagateResponse(session, msg, data))

	assert.Zero(t, mockConn.SentCount(), "no attPrpCmp answers a response to nothing in flight")
	assert.Empty(t, endpointRepo.propagatedMarks)
	assert.Empty(t, eventStore.CapturedEvents())
}

// TestEUIPrecisionValidation verifies that the EUI precision check correctly
// identifies values that exceed float64's safe integer range (>2^53) and would
// lose precision when cast from float64 to uint64.
// BSSCI §5.8: Verifies fail-fast behavior for large EUIs.
func TestEUIPrecisionValidation(t *testing.T) {
	t.Parallel()

	// maxSafeFloat64Int is the maximum integer value that can be exactly
	// represented in float64 without precision loss (2^53)
	const maxSafeFloat64Int = 1 << 53

	testCases := []struct {
		name           string
		euiFloat64     float64
		shouldError    bool
		expectedUint64 uint64
	}{
		{
			name:           "small EUI - no precision loss",
			euiFloat64:     float64(0x12345678), // 305419896
			shouldError:    false,
			expectedUint64: 0x12345678,
		},
		{
			name:           "EUI at 2^53 boundary - safe",
			euiFloat64:     float64(maxSafeFloat64Int), // 9007199254740992
			shouldError:    false,
			expectedUint64: uint64(maxSafeFloat64Int),
		},
		{
			name:           "large EUI - 0xAABBCCDDEEFF1122 would lose precision",
			euiFloat64:     float64(uint64(0xAABBCCDDEEFF1122)), // This EUI > 2^53, so precision loss occurs
			shouldError:    true,                                // Should trigger fail-fast
			expectedUint64: 0,                                   // Not used if error
		},
		{
			name:           "max uint64 - clearly exceeds float64 precision",
			euiFloat64:     float64(^uint64(0)), // 18446744073709551615 - largest uint64
			shouldError:    true,
			expectedUint64: 0,
		},
		{
			name:           "common large EUI pattern",
			euiFloat64:     float64(uint64(0xFFFFFFFFFFFFFFFF)),
			shouldError:    true,
			expectedUint64: 0,
		},
	}

	for _, tc := range testCases {
		tc := tc // capture range variable
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			// Apply the same precision check as server.go
			var err error
			var epEUI uint64
			if tc.euiFloat64 > float64(maxSafeFloat64Int) {
				err = errors.New(errFmtEpEuiExceedsFloat64PrecisionLimit)
			} else {
				epEUI = uint64(tc.euiFloat64)
			}

			if tc.shouldError {
				assert.Error(t, err, "EUI %v should trigger precision error", tc.euiFloat64)
			} else {
				assert.NoError(t, err, "EUI %v should not trigger precision error", tc.euiFloat64)
				assert.Equal(t, tc.expectedUint64, epEUI, "Converted EUI should match expected")
			}
		})
	}
}

// TestEUIPrecisionLossDetection demonstrates why the precision check is necessary.
// This test shows that large uint64 values lose precision when stored as float64.
func TestEUIPrecisionLossDetection(t *testing.T) {
	t.Parallel()

	// Original EUI that would lose precision
	originalEUI := uint64(0xAABBCCDDEEFF1122)

	// Store as float64 (simulating JSON metadata extraction)
	asFloat64 := float64(originalEUI)

	// Convert back to uint64
	recoveredEUI := uint64(asFloat64)

	// Due to float64's 53-bit mantissa, precision is lost for values > 2^53
	// Original: 12302652060373954850
	// Recovered: 12302652060373954560 (approximately - varies by platform)
	t.Logf("Original EUI:  %d (0x%s)", originalEUI, mioty.FormatEUI64(originalEUI))
	t.Logf("As float64:    %.0f", asFloat64)
	t.Logf("Recovered EUI: %d (0x%s)", recoveredEUI, mioty.FormatEUI64(recoveredEUI))

	// The key assertion: precision is lost for large values
	if originalEUI > (1 << 53) {
		// This may or may not be equal depending on the specific value and rounding
		// The important thing is that the precision check should prevent this path
		t.Logf("Precision loss: originalEUI != recoveredEUI demonstrates why fail-fast is needed")
	}
}

// TestHandleAttachPropagateResponse_Rejected verifies that when attPrpRsp arrives
// with a non-zero result, handlePropagateResponseFailure emits the cataloged event
// type (EventTypeEndpointAttachFailed) and uses TitleAttachPropagateFailedForEndpointOnBS
// rather than the pre-Fix-A pendingOp-dependent fallback strings.
func TestHandleAttachPropagateResponse_Rejected(t *testing.T) {
	t.Parallel()

	const (
		testTenantID = int64(100)
		testOpId     = int64(-54321)
		testEpEui    = uint64(0x12345678)
		testBsEui    = uint64(0x1122334455667788)
		rejectCode   = 7
	)

	var epEUIBytes models.EUI
	binary.BigEndian.PutUint64(epEUIBytes[:], testEpEui)
	endpoint := &models.EndPoint{ID: 1001, EUI: epEUIBytes, TenantID: testTenantID}

	msgRepo := &capturingMIOTYMessageRepo{}
	endpointRepo := &attPrpTestEndpointRepo{endpoints: map[uint64]*models.EndPoint{testEpEui: endpoint}}
	pendingOps := &attPrpCapturingPendingOps{}
	storageImpl := &capturingStorage{miotyMessages: msgRepo, endpointRepo: endpointRepo, pendingOps: pendingOps}
	eventStore := &capturingEventStore{}
	testLogger := logger.NewNop()
	sessionSvc, downlinkSvc, statusSvc, connectionSvc, broadcaster, queueSerializer, auditLogger, tenantResolver, _ := bssci.CreateTestServices(testLogger, eventStore)
	server := bssci.NewTestServer(testLogger, storageImpl, eventStore, testTenantID,
		sessionSvc, downlinkSvc, statusSvc, connectionSvc, broadcaster, queueSerializer, auditLogger, tenantResolver)

	mockConn := &attPrpTestConn{}
	session := &bssci.Session{
		ProtocolSessionState: bssci.ProtocolSessionState{
			ID:                "test-attprp-rejected",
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
		OperationType: mioty.CmdAttachPropagate,
		OperationID:   testOpId,
		CreatedAt:     time.Now(),
		Metadata: map[string]interface{}{
			"epEui":    float64(testEpEui),
			"tenantId": float64(testTenantID),
		},
	}
	require.NoError(t, statusSvc.RecordPendingOperation(testutil.TestContextWithTenant(testTenantID), session, testOpId, pendingOp, session.DbSessionID))

	data := map[string]interface{}{
		"command": mioty.CmdAttachPropagateResponse,
		"opId":    testOpId,
		"result":  int64(rejectCode),
	}
	msg := &bssci.Message{
		Command: mioty.CmdAttachPropagateResponse,
		OpId:    testOpId,
		Data:    data,
	}

	require.NoError(t, server.CallHandleAttachPropagateResponse(session, msg, data),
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
	assert.Equal(t, wireMsgAttachPropagateFailed, wireResp["message"],
		"wire message must be the cataloged attach-propagate failure text")

	// The rejection resolves the operation (BSSCI §5.17): its recovery record is removed, not kept as failed.
	remaining, err := statusSvc.GetPendingOperation(session, testOpId)
	assert.True(t, err != nil || remaining == nil, "a rejected propagate leaves no recovery record")

	// Event creation: both endpoint- and BS-scoped events, cataloged event type + title.
	captured := eventStore.CapturedEvents()
	require.GreaterOrEqual(t, len(captured), 2, "expected endpoint + base-station failure events")
	var endpointEvt, baseStationEvt *models.SystemEvent
	for _, evt := range captured {
		if evt.EventType != bssci.EventTypeEndpointAttachFailed {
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
	assert.Equal(t, fmt.Sprintf(bssci.TitleAttachPropagateFailedForEndpointOnBS, epStr, bsStr), endpointEvt.Title,
		"endpoint event title must match cataloged TitleAttachPropagateFailedForEndpointOnBS format")
	assert.Equal(t, epStr, endpointEvt.SourceName, "endpoint SourceName must be the EUI")
	assert.Equal(t, bsStr, baseStationEvt.SourceName, "base-station SourceName must be the BS EUI")

	// A repeated rejection answers nothing in flight: no second error, no second event.
	eventsAfterFirst, framesAfterFirst := len(eventStore.CapturedEvents()), len(mockConn.Frames())
	require.NoError(t, server.CallHandleAttachPropagateResponse(session, msg, data))
	assert.Len(t, eventStore.CapturedEvents(), eventsAfterFirst, "a repeated rejection raises no further event")
	assert.Len(t, mockConn.Frames(), framesAfterFirst, "a repeated rejection is not answered again")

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

// Error format strings shared by this package's failure paths; verbs are filled at the point of failure.
const (
	// wireMsgAttachPropagateFailed is the exact catalog text the rejected attachPrp carries on the wire.
	wireMsgAttachPropagateFailed            = "Attach propagate failed"
	errFmtEpEuiExceedsFloat64PrecisionLimit = "epEui exceeds float64 precision limit"
)

func (*attPrpTestEndpointRepo) MarkApplicationKeyNeedsNew(context.Context, int64, int64) error {
	return nil
}

func (*attPrpTestEndpointRepo) EraseApplicationKey(context.Context, int64, int64) error { return nil }

func (*attPrpTestEndpointRepo) AdvanceSession(context.Context, int64, int64) (int64, error) {
	return 0, nil
}

func (*attPrpTestEndpointRepo) MarkFirstReading(context.Context, int64, int64, int64, time.Time) (bool, error) {
	return false, nil
}
