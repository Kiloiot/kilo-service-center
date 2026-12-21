package bssciservices

import (
	"context"
	"errors"
	"sort"
	"testing"
	"time"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/endpoint"

	pkgbssci "github.com/Kiloiot/kilo-service-center/KC-Core/pkg/bssci"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/logger"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/propagation"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/testutil"
)

// Fixture broadcast errors aggregated by the propagation tests.
var (
	errTestBroadcastNetworkTimeout  = errors.New("session A: network timeout")
	errTestBroadcastInvalidEndpoint = errors.New("session B: invalid endpoint")
	errTestBroadcastDatabaseError   = errors.New("session C: database error")
)

// A reconnecting base station is sent attPrp for the endpoints the service
// center holds attached only, unidirectional ones included (BSSCI §5.8); one
// deregistered, detached or never attached stays off the station.
func TestReconcileResendsOnlyAttachedEndpoints(t *testing.T) {
	t.Parallel()

	const tenantID = int64(100)
	endpoints := []*models.EndPoint{
		{ID: 1001, TenantID: tenantID, Bidi: true, EpStatus: pkgbssci.EndpointStatusAttached},
		{ID: 1002, TenantID: tenantID, Bidi: false, EpStatus: pkgbssci.EndpointStatusAttached},
		{ID: 1003, TenantID: tenantID, Bidi: true, EpStatus: endpoint.EndpointStatusDetached},
		{ID: 1004, TenantID: tenantID, Bidi: false, EpStatus: endpoint.EndpointStatusDetached},
	}
	env := newPropagationTestEnv(t, endpoints...)
	session := propagation.BaseStationSession{ID: "session-1", BaseStationEUI: 0x0011223344556677, TenantID: tenantID, Reach: propagation.NewReach(false, tenantID)}

	require.NoError(t, env.service.ReconcileBaseStation(testutil.TestContext(), session, nil))

	var resent []int64
	for _, call := range env.sender.calls {
		resent = append(resent, call.endpoint.ID)
	}
	assert.ElementsMatch(t, []int64{1001, 1002}, resent, "only the attached endpoints are propagated again")
}

// TestUnidirectionalEndpointPropagated verifies BSSCI §5.8: unidirectional (Class Z)
// endpoints are propagated to base stations. The spec states attPrp is "required for
// unidirectional End Points" for offline preattachment.
func TestUnidirectionalEndpointPropagated(t *testing.T) {
	t.Parallel()

	const tenantID = int64(100)

	endpoint := &models.EndPoint{
		ID:       1001,
		TenantID: tenantID,
		Bidi:     false, // Class Z unidirectional
		EpStatus: pkgbssci.EndpointStatusAttached,
	}

	env := newPropagationTestEnv(t, endpoint)

	session := propagation.BaseStationSession{
		ID:             "session-1",
		BaseStationEUI: 0x0011223344556677,
		TenantID:       tenantID,
		Reach:          propagation.NewReach(false, tenantID),
	}

	ctx := testutil.TestContext()
	err := env.service.ReconcileBaseStation(ctx, session, nil)

	require.NoError(t, err, "reconciliation should succeed")

	// BSSCI §5.8: Unidirectional endpoints MUST be propagated
	require.Len(t, env.sender.calls, 1, "unidirectional endpoint should receive propagate")
	assert.Equal(t, "session-1", env.sender.calls[0].sessionID)
	assert.False(t, env.sender.calls[0].endpoint.Bidi, "bidi should be false in attPrp")
}

// TestMultiBSPropagation verifies BSSCI §5.8: an attached endpoint another base
// station already confirmed is still propagated to a NEW base station.
func TestMultiBSPropagation(t *testing.T) {
	t.Parallel()

	const tenantID = int64(100)

	attachedStatus := pkgbssci.EndpointStatusAttached

	endpoint := &models.EndPoint{
		ID:              1001,
		TenantID:        tenantID,
		Bidi:            true,
		EpStatus:        pkgbssci.EndpointStatusAttached,
		PropagateStatus: &attachedStatus, // Already propagated to BS-A
	}

	env := newPropagationTestEnv(t, endpoint)

	// NEW base station BS-B connects
	sessionBSB := propagation.BaseStationSession{
		ID:             "session-bs-b",
		BaseStationEUI: 0x1122334455667788,
		// Different BS
		TenantID: tenantID,
		Reach:    propagation.NewReach(false, tenantID),
	}

	ctx := testutil.TestContext()
	err := env.service.ReconcileBaseStation(ctx, sessionBSB, nil)

	require.NoError(t, err, "reconciliation should succeed")

	// BSSCI §5.8: BS-B MUST receive attPrp even though PropagateStatus is "attached"
	require.Len(t, env.sender.calls, 1, "new BS should receive attPrp for already-attached endpoint")
	assert.Equal(t, "session-bs-b", env.sender.calls[0].sessionID)
}

// --- Test Infrastructure ---

type propagationTestEnv struct {
	service *propagationService
	repo    *fakeEndpointRepo
	sender  *mockAttachPropagateSender
}

// attachmentDecidedAt is when the test attachments were decided.
var attachmentDecidedAt = time.Date(2027, time.March, 1, 9, 0, 0, 0, time.UTC)

func newPropagationTestEnv(t *testing.T, endpoints ...*models.EndPoint) *propagationTestEnv {
	t.Helper()

	repo := newFakeEndpointRepo(endpoints...)
	sender := &mockAttachPropagateSender{}
	logger := logger.NewNop()

	service := NewPropagationService(repo, sender, logger).(*propagationService)

	return &propagationTestEnv{
		service: service,
		repo:    repo,
		sender:  sender,
	}
}

// mockAttachPropagateSender captures the attPrp and detPrp each session is sent.
type mockAttachPropagateSender struct {
	calls    []propagateCall
	detaches []detachCall
}

type detachCall struct {
	sessionID   string
	endpointEUI uint64
	owner       int64
}

type propagateCall struct {
	sessionID string
	endpoint  *models.EndPoint
}

func (m *mockAttachPropagateSender) SendAttachPropagateBySessionID(_ context.Context, sessionID string, endpoint *models.EndPoint) error {
	m.calls = append(m.calls, propagateCall{sessionID: sessionID, endpoint: endpoint})
	return nil
}

func (m *mockAttachPropagateSender) SendAttachPropagateToSessions(ctx context.Context, sessionIDs []string, endpoint *models.EndPoint) []error {
	var errs []error
	for _, sessionID := range sessionIDs {
		if err := m.SendAttachPropagateBySessionID(ctx, sessionID, endpoint); err != nil {
			errs = append(errs, err)
		}
	}
	return errs
}

func (m *mockAttachPropagateSender) SendDetachPropagate(sessionID string, endpoint pkgbssci.PropagatedEndpoint) error {
	m.detaches = append(m.detaches, detachCall{sessionID: sessionID, endpointEUI: endpoint.EUI, owner: endpoint.TenantID})
	return nil
}

// fakeEndpointRepo provides the endpoints of every tenant without a database,
// a page at a time in ascending id like the repository.
type fakeEndpointRepo struct {
	endpoints           []*models.EndPoint
	attachmentChangedAt map[int64]time.Time
	pageSizes           []int
}

// attachmentChanged records when the service center last changed an endpoint's attachment.
func (f *fakeEndpointRepo) attachmentChanged(endpointID int64, at time.Time) {
	f.attachmentChangedAt[endpointID] = at
}

func newFakeEndpointRepo(endpoints ...*models.EndPoint) *fakeEndpointRepo {
	return &fakeEndpointRepo{endpoints: endpoints, attachmentChangedAt: make(map[int64]time.Time)}
}

// listed returns a page of clones of the endpoints keep selects, so tests
// cannot mutate the store.
func (f *fakeEndpointRepo) listed(afterID int64, limit int, keep func(*models.EndPoint) bool) models.EndpointPage {
	sorted := append([]*models.EndPoint(nil), f.endpoints...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].ID < sorted[j].ID })
	var page models.EndpointPage
	for _, ep := range sorted {
		if ep.ID <= afterID || !keep(ep) {
			continue
		}
		clone := *ep
		page.Endpoints = append(page.Endpoints, &clone)
		if len(page.Endpoints) == limit {
			page.NextAfterID = ep.ID
			break
		}
	}
	f.pageSizes = append(f.pageSizes, len(page.Endpoints))
	return page
}

func (f *fakeEndpointRepo) ListByStatus(_ context.Context, status string, afterID int64, limit int) (models.EndpointPage, error) {
	return f.listed(afterID, limit, func(ep *models.EndPoint) bool { return ep.EpStatus == status }), nil
}

func (f *fakeEndpointRepo) ListAttachmentChangedSince(_ context.Context, status string, since *time.Time, afterID int64, limit int) (models.EndpointPage, error) {
	return f.listed(afterID, limit, func(ep *models.EndPoint) bool {
		at, recorded := f.attachmentChangedAt[ep.ID]
		return ep.EpStatus == status && recorded && (since == nil || at.After(*since))
	}), nil
}

func (f *fakeEndpointRepo) ListTenantByStatus(_ context.Context, tenantID int64, status string, afterID int64, limit int) (models.EndpointPage, error) {
	return f.listed(afterID, limit, func(ep *models.EndPoint) bool { return ep.TenantID == tenantID && ep.EpStatus == status }), nil
}

func (f *fakeEndpointRepo) ListTenantAttachmentChangedSince(_ context.Context, tenantID int64, status string, since *time.Time, afterID int64, limit int) (models.EndpointPage, error) {
	return f.listed(afterID, limit, func(ep *models.EndPoint) bool {
		at, recorded := f.attachmentChangedAt[ep.ID]
		return ep.TenantID == tenantID && ep.EpStatus == status && recorded && (since == nil || at.After(*since))
	}), nil
}

func (f *fakeEndpointRepo) GetByID(_ context.Context, id int64, tenantID int64) (*models.EndPoint, error) {
	for _, ep := range f.endpoints {
		if ep.ID == id && ep.TenantID == tenantID {
			clone := *ep
			return &clone, nil
		}
	}
	return nil, nil
}

// Remaining interface methods not used in these tests
func (f *fakeEndpointRepo) Create(context.Context, *models.EndPoint) error { return nil }

func (f *fakeEndpointRepo) GetByEUI(context.Context, int64, []byte) (*models.EndPoint, error) {
	return nil, nil
}

func (f *fakeEndpointRepo) Get(context.Context, models.EUI) (*models.EndPoint, error) {
	return nil, nil
}
func (f *fakeEndpointRepo) CountByTenant(context.Context, int64) (int64, error) { return 0, nil }
func (f *fakeEndpointRepo) ListByTenantPaginated(context.Context, int64, int, int) ([]*models.EndPoint, error) {
	return nil, nil
}
func (f *fakeEndpointRepo) Update(context.Context, *models.EndPoint) error { return nil }
func (f *fakeEndpointRepo) UpdateLastSeen(context.Context, int64, models.EUI, uint32) error {
	return nil
}

func (f *fakeEndpointRepo) UpdateRadioMetricsSelective(context.Context, int64, models.EUI, models.RadioMetricsUpdate) error {
	return nil
}

func (f *fakeEndpointRepo) EndpointRegistrationUpdate(context.Context, int64, int64, models.EndpointRegistrationParams) error {
	return nil
}

func (f *fakeEndpointRepo) EndpointAttachmentStateUpdate(context.Context, int64, int64, models.EndpointAttachmentStateParams) error {
	return nil
}

func (f *fakeEndpointRepo) AttachmentStands(context.Context, int64, int64, *time.Time) (bool, error) {
	return true, nil
}

func (f *fakeEndpointRepo) DetachmentStands(context.Context, uint64, *time.Time) (bool, error) {
	return true, nil
}

func (f *fakeEndpointRepo) MarkAttachmentPropagated(context.Context, int64, int64, *time.Time, *uint64) error {
	return nil
}

func (f *fakeEndpointRepo) EndpointDetachStateUpdate(context.Context, int64, int64, models.EndpointDetachStateParams) error {
	return nil
}

func (f *fakeEndpointRepo) GetPreferredBsEui(context.Context, int64, []byte) (*uint64, bool, error) {
	return nil, false, nil
}

func (f *fakeEndpointRepo) DeleteByTenant(context.Context, int64, []byte) (int64, error) {
	return 0, nil
}

func (f *fakeEndpointRepo) UpdateWithEUI(_ context.Context, _ int64, _ []byte, ep *models.EndPoint) (*models.EndPoint, error) {
	return ep, nil
}

func (f *fakeEndpointRepo) CheckEUIUnique(_ context.Context, _ []byte) error {
	return nil
}

// TestAggregateErrors_BroadcastErrorAggregation verifies that aggregateErrors
// wraps multiple broadcast failures into a single error that carries the
// catalog message, the failure count, and the first underlying error reachable
// via errors.Is. Replaces the obsolete
// Test_SendAttachPropagateBySessionID_BroadcastErrorAggregation regression,
// which targeted a session-specific method that does not aggregate.
func TestAggregateErrors_BroadcastErrorAggregation(t *testing.T) {
	first := errTestBroadcastNetworkTimeout
	errs := []error{
		first,
		errTestBroadcastInvalidEndpoint,
		errTestBroadcastDatabaseError,
	}

	err := aggregateErrors(errs)
	require.Error(t, err)

	msg := err.Error()
	assert.Contains(t, msg, "3 failures", "error message must include failure count")
	assert.Contains(t, msg,
		pkgbssci.ResolveErrorMessage(pkgbssci.ErrPropagationBroadcastFailure),
		"error message must include the catalog-derived prefix")
	assert.True(t, errors.Is(err, first), "first underlying error must be reachable via errors.Is")
}

func TestAggregateErrors_NoErrors(t *testing.T) {
	assert.NoError(t, aggregateErrors(nil))
	assert.NoError(t, aggregateErrors([]error{}))
}

// A reconciliation reads the attachments a page at a time and sends every
// one with the attachment decision it was read under.
func TestReconcileSendsEveryAttachmentAPageAtATime(t *testing.T) {
	const endpoints = 5_000
	stored := make([]*models.EndPoint, 0, endpoints)
	for id := int64(1); id <= endpoints; id++ {
		stored = append(stored, &models.EndPoint{ID: id, TenantID: 1 + id%3, EpStatus: pkgbssci.EndpointStatusAttached, AttachmentChangedAt: &attachmentDecidedAt})
	}
	env := newPropagationTestEnv(t, stored...)

	require.NoError(t, env.service.ReconcileBaseStation(testutil.TestContext(), propagation.BaseStationSession{ID: "station", Reach: propagation.NewReach(true, 0)}, nil))

	require.Len(t, env.sender.calls, endpoints)
	for _, call := range env.sender.calls {
		require.Equal(t, &attachmentDecidedAt, call.endpoint.AttachmentChangedAt)
	}
	var maxPage int
	for _, size := range env.repo.pageSizes {
		maxPage = max(maxPage, size)
	}
	assert.Equal(t, reconcilePageSize, maxPage, "no page holds more than the page size")
	assert.Len(t, env.repo.pageSizes, endpoints/reconcilePageSize+1, "the last full page is followed by one empty read")
}
