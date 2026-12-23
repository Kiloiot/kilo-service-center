package grpc

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	pb "github.com/Kiloiot/kilo-service-center/KC-Core/api/gen/kilocenter/v1"
	"github.com/Kiloiot/kilo-service-center/KC-Core/internal/testsupport/stationtest"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/authz"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/bssci"
	grpcerrors "github.com/Kiloiot/kilo-service-center/KC-Core/pkg/grpc"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/logger"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/stationview"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/testutil"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/mioty"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
	"github.com/Kiloiot/kilo-service-center/pkg/clock"
	pkgcontext "github.com/Kiloiot/kilo-service-center/pkg/context"
)

const (
	sharedQueID      = int64(6161)
	sharedDlRxSnr    = 9.5
	sharedDlRxRssi   = -101.0
	sharedEndpointEp = "70B3D56770116161"
)

var sharedOrg = uuid.MustParse("1d6b0d52-6a0e-4a3c-9a43-2f3c6c0e6161")

// sharedStations is the station view of a network where each tenant owns one station.
func sharedStations() StationSight {
	return stationtest.Directory(stationtest.Owners{sharedTenant: {sharedOwnBS}, sharedOtherTenant: {sharedOtherBS}})
}

// otherStationRow is a downlink of the tenant's endpoint that another
// tenant's station carried.
func otherStationRow() *storage.DownlinkMessage {
	return &storage.DownlinkMessage{
		ID: 1, QueID: sharedQueID, EPEUI: sharedEndpointEp, Status: mioty.DLQueueStatusTransmitted, BsEui: sharedOtherBS,
		Payload: []byte{0x01},
	}
}

// sharedDownlinks answers every downlink and DL RX read with a row another
// tenant's station carried, filtering by station as the repositories do.
type sharedDownlinks struct {
	fakeMessageSvc
	queueAsked, resultsAsked int
}

func (d *sharedDownlinks) ListDownlinkQueue(_ context.Context, _ int64, filter storage.DownlinkQueueFilter, _, _ int) ([]*storage.DownlinkMessage, int64, error) {
	d.queueAsked++
	if filter.BsEUI != nil && mioty.EUI64FromBytes(filter.BsEUI[:]) != sharedOtherBS {
		return nil, 0, nil
	}
	return []*storage.DownlinkMessage{otherStationRow()}, 1, nil
}

func (d *sharedDownlinks) GetDownlinkResults(_ context.Context, _ int64, _ *uuid.UUID, filter storage.DownlinkResultFilter, _, _ int) ([]*storage.DownlinkMessage, int, error) {
	d.resultsAsked++
	if filter.BsEUI != nil && mioty.EUI64FromBytes(filter.BsEUI) != sharedOtherBS {
		return nil, 0, nil
	}
	return []*storage.DownlinkMessage{otherStationRow()}, 1, nil
}

func (d *sharedDownlinks) UpdatePendingDownlink(_ context.Context, _ int64, _ *uuid.UUID, _ []byte, queID int64, _ storage.DownlinkPatch) (*storage.DownlinkMessage, error) {
	row := otherStationRow()
	row.QueID, row.Status = queID, mioty.DLQueueStatusPending
	return row, nil
}

func (d *sharedDownlinks) GetDLRXStatusByEndpoint(_ context.Context, _ int64, epEui []byte, _, _ int, _, _ *time.Time) ([]*mioty.DLRXStatus, int, error) {
	return []*mioty.DLRXStatus{{
		EpEui: epEui, BsEui: mioty.EUI64Bytes(sharedOtherBS), DlRxSnr: sharedDlRxSnr, DlRxRssi: sharedDlRxRssi, CreatedAt: time.Now(),
	}}, 1, nil
}

func (d *sharedDownlinks) ServingStation(context.Context, int64, uint64) (uint64, bool, error) {
	return sharedOtherBS, true, nil
}

// sharedQueries keeps one DL RX status query another tenant's station sent.
type sharedQueries struct{}

func (sharedQueries) GetDLRXStatusQueryHistory(_ context.Context, _ int64, epEui []byte, _, _ int, _, _ *time.Time) ([]*mioty.DLRXStatusQuery, int, error) {
	return []*mioty.DLRXStatusQuery{{EpEui: epEui, BsEui: mioty.EUI64Bytes(sharedOtherBS), Status: "received", RequestedAt: time.Now()}}, 1, nil
}

func (sharedQueries) GetDLRXStatusQueryStats(context.Context, int64, []byte, *time.Time, *time.Time) (int64, int64, int64, error) {
	return 0, 1, 0, nil
}

// disconnectedStations has no session for any station.
type disconnectedStations struct{ *mockSessionDir }

func (disconnectedStations) FindSessionForEndpointAttachment(uint64) (string, error) {
	return "", bssci.ErrSessionNotFound
}

// registeredSince has every endpoint registered since the epoch.
type registeredSince struct{}

func (registeredSince) Start(context.Context, int64, []byte, *time.Time) (*time.Time, bool, error) {
	since := time.Unix(0, 0)
	return &since, true, nil
}

// heardByBothStations is the statistics of an endpoint whose uplinks both
// tenants' stations received first.
type heardByBothStations struct{}

func (heardByBothStations) GetMessageStatsByEndpointSince(context.Context, uint64, int64, time.Time) (*mioty.MessageStats, error) {
	return &mioty.MessageStats{TotalCount: 4, BaseStations: []uint64{sharedOwnBS, sharedOtherBS}}, nil
}

func sharedDownlinkService(downlinks *sharedDownlinks) *CoreService {
	endpoints := &mockEndpointSvcIsolation{getByEUIFunc: func(_ context.Context, _ []byte, tenantID int64) (*models.EndPoint, error) {
		return &models.EndPoint{TenantID: tenantID, EUI: models.EUIFromString(sharedEndpointEp), EpStatus: "attached"}, nil
	}}
	svc := testCoreService(coreFields{
		log: logger.NewNop(), messageSvc: downlinks, endpointSvc: endpoints, dlrxStorage: sharedQueries{},
		sessionDir: disconnectedStations{&mockSessionDir{}}, endpointStatsStore: heardByBothStations{}, registrationWindow: registeredSince{},
		stationView: sharedStations(),
	})
	svc.servingStations = downlinks
	return svc
}

func sharedOrgCtx(admin bool) context.Context {
	ctx := pkgcontext.WithUserID(testutil.TestContextWithTenantAndOrg(sharedTenant, sharedOrg), auditTestActor)
	if admin {
		return authz.WithRoles(ctx, authz.AllRoles)
	}
	return ctx
}

func TestDownlinks_NeverNameAnotherTenantsStation(t *testing.T) {
	svc := sharedDownlinkService(&sharedDownlinks{})
	ctx := sharedOrgCtx(false)

	queue, err := svc.ListDownlinkQueue(ctx, &pb.ListDownlinkQueueRequest{})
	require.NoError(t, err)
	require.Len(t, queue.Messages, 1, "the tenant's downlink is still listed")
	assertNamesNoOtherStation(t, queue)

	results, err := svc.GetDownlinkResults(ctx, &pb.GetDownlinkResultsRequest{})
	require.NoError(t, err)
	require.Len(t, results.Results, 1)
	assertNamesNoOtherStation(t, results)

	updated, err := svc.UpdatePendingDownlink(ctx, &pb.UpdatePendingDownlinkRequest{EpEui: sharedEndpointEp, QueId: sharedQueID, Payloads: [][]byte{{0xAA}}})
	require.NoError(t, err)
	assertNamesNoOtherStation(t, updated)
}

func TestDownlinks_AnotherTenantsStationFilterFindsNothing(t *testing.T) {
	downlinks := &sharedDownlinks{}
	svc := sharedDownlinkService(downlinks)
	ctx := sharedOrgCtx(false)
	other := mioty.FormatEUI64(sharedOtherBS)

	queue, err := svc.ListDownlinkQueue(ctx, &pb.ListDownlinkQueueRequest{BsEui: other})
	require.NoError(t, err)
	assert.Empty(t, queue.Messages)
	assert.Zero(t, queue.TotalCount)

	results, err := svc.GetDownlinkResults(ctx, &pb.GetDownlinkResultsRequest{BsEui: other})
	require.NoError(t, err)
	assert.Empty(t, results.Results)
	assert.Zero(t, results.TotalCount)
}

func TestDLRXStatus_NeverNamesAnotherTenantsStation(t *testing.T) {
	svc := sharedDownlinkService(&sharedDownlinks{})
	ctx := sharedOrgCtx(false)

	statuses, err := svc.GetDLRXStatus(ctx, &pb.GetDLRXStatusRequest{EpEui: sharedEndpointEp})
	require.NoError(t, err)
	require.Len(t, statuses.Statuses, 1, "the endpoint's report is still listed")
	assert.InDelta(t, sharedDlRxSnr, statuses.Statuses[0].DlRxSnr, 0, "with its signal")
	assertNamesNoOtherStation(t, statuses)

	queries, err := svc.GetDLRXStatusQueries(ctx, &pb.GetDLRXStatusQueriesRequest{EpEui: sharedEndpointEp})
	require.NoError(t, err)
	require.Len(t, queries.Queries, 1)
	assertNamesNoOtherStation(t, queries)

	query, err := svc.QueryDLRXStatus(ctx, &pb.QueryDLRXStatusRequest{EpEui: sharedEndpointEp})
	require.NoError(t, err)
	assert.False(t, query.QueryInitiated)
	assertNamesNoOtherStation(t, query)
}

func TestEndpoint_NeverNamesOrCountsAnotherTenantsStation(t *testing.T) {
	svc := sharedDownlinkService(&sharedDownlinks{})
	ctx := sharedOrgCtx(false)

	endpoint, err := svc.GetEndPoint(ctx, &pb.GetEndPointRequest{EpEui: sharedEndpointEp})
	require.NoError(t, err)
	assert.Empty(t, endpoint.ServingBsEui)

	stats, err := svc.GetEndPointStats(ctx, &pb.GetEndPointStatsRequest{EpEui: sharedEndpointEp})
	require.NoError(t, err)
	assert.Equal(t, int64(1), stats.UniqueEndpoints, "only the tenant's own station counts")
	assert.Equal(t, int64(4), stats.TotalCount)
}

func TestDownlinksAndEndpoint_AnAdministratorSeesEveryStation(t *testing.T) {
	svc := sharedDownlinkService(&sharedDownlinks{})
	ctx := sharedOrgCtx(true)
	other := mioty.FormatEUI64(sharedOtherBS)

	queue, err := svc.ListDownlinkQueue(ctx, &pb.ListDownlinkQueueRequest{BsEui: other})
	require.NoError(t, err)
	require.Len(t, queue.Messages, 1)
	assert.Equal(t, other, queue.Messages[0].BsEui)

	statuses, err := svc.GetDLRXStatus(ctx, &pb.GetDLRXStatusRequest{EpEui: sharedEndpointEp})
	require.NoError(t, err)
	require.Len(t, statuses.Statuses, 1)
	assert.Equal(t, other, statuses.Statuses[0].BsEui)

	query, err := svc.QueryDLRXStatus(ctx, &pb.QueryDLRXStatusRequest{EpEui: sharedEndpointEp})
	require.NoError(t, err)
	assert.Contains(t, query.Message, other)

	endpoint, err := svc.GetEndPoint(ctx, &pb.GetEndPointRequest{EpEui: sharedEndpointEp})
	require.NoError(t, err)
	assert.Equal(t, other, endpoint.ServingBsEui)

	stats, err := svc.GetEndPointStats(ctx, &pb.GetEndPointStatsRequest{EpEui: sharedEndpointEp})
	require.NoError(t, err)
	assert.Equal(t, int64(2), stats.UniqueEndpoints)
}

// unreachableStations fails every station lookup.
type unreachableStations struct{}

func (unreachableStations) Sight(context.Context, stationview.Viewer, ...uint64) (stationview.Sight, error) {
	return stationview.Sight{}, errors.New("registry down")
}

func TestEndpointStats_FailWhenTheStationsCannotBeFound(t *testing.T) {
	svc := sharedDownlinkService(&sharedDownlinks{})
	svc.EndpointHandlers.stationView = unreachableStations{}

	_, err := svc.GetEndPointStats(sharedOrgCtx(false), &pb.GetEndPointStatsRequest{EpEui: sharedEndpointEp})

	assertCode(t, err, grpcerrors.ErrTokenGetEndpointStatsFailed)
	endpoint, err := svc.GetEndPoint(sharedOrgCtx(false), &pb.GetEndPointRequest{EpEui: sharedEndpointEp})
	require.NoError(t, err, "the detail is read without its serving station")
	assert.Empty(t, endpoint.ServingBsEui)
}

func TestConstructors_RequireTheStationView(t *testing.T) {
	_, err := NewEndpointHandlers(EndpointHandlerDeps{Endpoints: &fakeEndpointSvc{}, Attachment: &mockEndpointAttachmentSvc{},
		Clock: clock.SystemClock{}, KeyReveals: &captureAuditRecorder{}, Modes: switchOff{}}, &captureAuditRecorder{}, &mockLogger{})
	require.EqualError(t, err, errMsgStationViewCannotBeNil)

	deps := downlinkHandlerDeps(t, downlinkFakes{})
	deps.StationView = nil
	_, err = NewDownlinkHandlers(deps, &mockLogger{})
	require.EqualError(t, err, errMsgStationViewCannotBeNil)

	_, err = NewDLRXHandlers(DLRXHandlerDeps{Queries: sharedQueries{}, Statuses: &fakeMessageSvc{}, Stations: &fakeMessageSvc{},
		Commander: &fakeDownlinkCmd{}, Sessions: &fakeSessionDirectory{}}, &mockLogger{})
	require.EqualError(t, err, errMsgStationViewCannotBeNil)
}
