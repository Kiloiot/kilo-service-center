package grpc

import (
	"context"
	"encoding/hex"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	pb "github.com/Kiloiot/kilo-service-center/KC-Core/api/gen/kilocenter/v1"
	"github.com/Kiloiot/kilo-service-center/KC-Core/internal/adapters/streamwake"
	"github.com/Kiloiot/kilo-service-center/KC-Core/internal/services/activity"
	"github.com/Kiloiot/kilo-service-center/KC-Core/internal/services/adapters"
	"github.com/Kiloiot/kilo-service-center/KC-Core/internal/services/grpcservices"
	messagesservice "github.com/Kiloiot/kilo-service-center/KC-Core/internal/services/messages"
	"github.com/Kiloiot/kilo-service-center/KC-Core/internal/testsupport/stationtest"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/authz"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/logger"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/testutil"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/mioty"
)

const (
	sharedTenant      = int64(61)
	sharedOtherTenant = int64(62)
	sharedUplinkID    = "6a0f4d1e-2b3c-4d5e-8f60-718293a4b5c6"
	sharedEndpoint    = uint64(0x70B3D56770116161)
	sharedOwnBS       = uint64(0x70B3D59CD0006101)
	sharedOtherBS     = uint64(0x70B3D59CD0006201)
	sharedOtherBS2    = uint64(0x70B3D59CD0006202)
	sharedOtherRssi   = -71.0
	sharedOtherSnr    = 14.0
	sharedOwnRssi     = -98.0
	sharedOwnSnr      = 2.5
	sharedWeakRssi    = -85.0
	sharedWeakSnr     = 9.0
	sharedPageSize    = 10
	sharedPoll        = 5 * time.Millisecond
	sharedWait        = 300 * time.Millisecond
)

// sharedNetwork stores one uplink of the tenant's endpoint that another
// tenant's station heard best and the tenant's own station heard too, and
// answers reads as the repository does; a stream's first read finds it not
// yet stored.
type sharedNetwork struct {
	mu      sync.Mutex
	stored  bool
	uplinks []*mioty.ULDataMessage
}

func newSharedNetwork() *sharedNetwork {
	return &sharedNetwork{uplinks: []*mioty.ULDataMessage{{
		ID: sharedUplinkID, CommandType: mioty.CmdULData, TenantID: sharedTenant, EpEui: sharedEndpoint,
		BsEui: sharedOtherBS, RxTime: time.Now().UnixNano(), StoredAt: time.Now().Add(time.Hour),
		RSSI: sharedOtherRssi, SNR: sharedOtherSnr, UserData: []byte{0x42},
		BaseStations: []mioty.BaseStationReception{
			{BsEui: sharedOtherBS, Rssi: sharedOtherRssi, Snr: sharedOtherSnr},
			{BsEui: sharedOtherBS2, Rssi: sharedWeakRssi, Snr: sharedWeakSnr},
			{BsEui: sharedOwnBS, Rssi: sharedOwnRssi, Snr: sharedOwnSnr},
		},
	}}}
}

func (n *sharedNetwork) matches(uplink *mioty.ULDataMessage, filter mioty.ULDataMessageFilter) bool {
	if uplink.TenantID != filter.TenantID {
		return false
	}
	if filter.BsEui != nil {
		if _, received := uplink.ReceptionAt(*filter.BsEui); uplink.BsEui != *filter.BsEui && !received {
			return false
		}
	}
	if filter.EpEui != nil && uplink.EpEui != *filter.EpEui {
		return false
	}
	if filter.StoredSince != nil && uplink.StoredAt.Before(*filter.StoredSince) {
		return false
	}
	if filter.SearchTerm != nil {
		term := strings.ToLower(*filter.SearchTerm)
		return strings.Contains(hex.EncodeToString(mioty.EUI64Bytes(uplink.EpEui)), term) ||
			strings.Contains(hex.EncodeToString(uplink.UserData), term)
	}
	return true
}

func (n *sharedNetwork) ListULDataMessages(_ context.Context, filter mioty.ULDataMessageFilter) ([]*mioty.ULDataMessage, int64, error) {
	var listed []*mioty.ULDataMessage
	for _, uplink := range n.uplinks {
		if n.matches(uplink, filter) {
			listed = append(listed, uplink)
		}
	}
	return listed, int64(len(listed)), nil
}

func (n *sharedNetwork) ListStoredULData(ctx context.Context, filter mioty.ULDataMessageFilter) ([]*mioty.ULDataMessage, error) {
	n.mu.Lock()
	stored := n.stored
	n.stored = true
	n.mu.Unlock()
	if !stored {
		return nil, nil
	}
	listed, _, err := n.ListULDataMessages(ctx, filter)
	if filter.Offset >= len(listed) {
		return nil, err
	}
	return listed[filter.Offset:], err
}

func (n *sharedNetwork) GetULDataMessage(_ context.Context, id string, tenantID int64) (*mioty.ULDataMessage, error) {
	for _, uplink := range n.uplinks {
		if uplink.ID == id && uplink.TenantID == tenantID {
			return uplink, nil
		}
	}
	return nil, storage.ErrNotFound
}

func (n *sharedNetwork) GetBaseStationMessageStats(ctx context.Context, tenantID int64, bsEui []byte, _, _ *time.Time) (*mioty.BaseStationMessageStats, error) {
	listed, total, err := n.ListULDataMessages(ctx, mioty.ULDataMessageFilter{TenantID: tenantID, BsEui: mioty.OptionalEUI64FromBytes(bsEui)})
	stats := &mioty.BaseStationMessageStats{TotalMessages: total}
	if len(listed) > 0 {
		stats.TotalEndpoints, stats.AvgRSSI, stats.AvgSNR = 1, listed[0].RSSI, listed[0].SNR
		first := time.Unix(0, listed[0].RxTime)
		stats.FirstMessageAt, stats.LastMessageAt = &first, &first
	}
	return stats, err
}

// noEvents is a station and endpoint without events.
type noEvents struct{}

func (noEvents) ListByBaseStation(context.Context, int64, []byte, *grpcservices.EventFilters, int, int) ([]*grpcservices.Event, int64, error) {
	return nil, 0, nil
}

func (noEvents) ListByEndPoint(context.Context, int64, []byte, *grpcservices.EventFilters, int, int) ([]*grpcservices.Event, int64, error) {
	return nil, 0, nil
}

// everRegistered has every endpoint registered for as long as it was heard.
type everRegistered struct{}

func (everRegistered) Start(_ context.Context, _ int64, _ []byte, requested *time.Time) (*time.Time, bool, error) {
	return requested, true, nil
}

// sharedNetworkService serves the uplinks through the real listing service
// and storage adapter; each tenant owns one station.
func sharedNetworkService() *CoreService {
	return serviceOver(newSharedNetwork())
}

func serviceOver(network *sharedNetwork) *CoreService {
	owners := stationtest.Owners{sharedTenant: {sharedOwnBS}, sharedOtherTenant: {sharedOtherBS, sharedOtherBS2}}
	listing := messagesservice.New(adapters.NewMessageListingStoreAdapter(network), everRegistered{},
		stationtest.Directory(owners), sharedPoll, time.Second, streamwake.NewSignal(), 0, logger.NewNop())
	return testCoreService(coreFields{
		log: testLogger{}, msgListingSvc: listing, activitySvc: activity.New(noEvents{}, listing, logger.NewNop()),
	})
}

func sharedTenantCtx() context.Context {
	return testutil.TestContextWithTenant(sharedTenant)
}

func sharedAdminCtx() context.Context {
	return authz.WithRoles(testutil.TestContextWithTenant(sharedTenant), authz.AllRoles)
}

var (
	otherStationHex  = strings.ToLower(mioty.FormatEUI64(sharedOtherBS))
	otherStation2Hex = strings.ToLower(mioty.FormatEUI64(sharedOtherBS2))
)

// assertNamesNoOtherStation fails when the rendered answer names the other
// tenant's station anywhere.
func assertNamesNoOtherStation(t *testing.T, answer proto.Message) {
	t.Helper()
	text := strings.ToLower(protojson.Format(answer))
	assert.NotContains(t, text, otherStationHex, "the answer names another tenant's station")
	assert.NotContains(t, text, strings.ToUpper(otherStationHex))
	assert.NotContains(t, text, otherStation2Hex)
}

// collectingStream keeps what a server stream sends.
type collectingStream[T any] struct {
	grpc.ServerStreamingServer[T]
	ctx  context.Context
	sent []*T
}

func (s *collectingStream[T]) Context() context.Context { return s.ctx }

func (s *collectingStream[T]) SendHeader(metadata.MD) error { return nil }

func (s *collectingStream[T]) Send(m *T) error {
	s.sent = append(s.sent, m)
	return nil
}

// receiveUntil collects what a server stream sends until it ends or the wait is over.
func receiveUntil[T any](t *testing.T, run func(stream *collectingStream[T]) error) []*T {
	t.Helper()
	ctx, cancel := context.WithTimeout(sharedTenantCtx(), sharedWait)
	defer cancel()
	stream := &collectingStream[T]{ctx: ctx}
	if err := run(stream); err != nil {
		require.ErrorIs(t, err, context.DeadlineExceeded)
	}
	return stream.sent
}

func TestUplinks_NeverNameAnotherTenantsStation(t *testing.T) {
	svc := sharedNetworkService()
	ctx := sharedTenantCtx()
	own := mioty.FormatEUI64(sharedOwnBS)

	got, err := svc.GetMessage(ctx, &pb.GetMessageRequest{Id: sharedUplinkID})
	require.NoError(t, err)
	assertNamesNoOtherStation(t, got)
	assert.Equal(t, own, got.BsEui, "the tenant's own reception stands as the primary one")
	assert.Equal(t, sharedOwnRssi, got.Rssi)
	require.Len(t, got.BaseStations, 1, "only the tenant's own reception is listed; foreign receptions show neither station nor signal")
	assert.Equal(t, own, got.BaseStations[0].BsEui)
	assert.Equal(t, sharedOwnRssi, got.BaseStations[0].Rssi)

	listed, err := svc.ListMessages(ctx, &pb.ListMessagesRequest{PageSize: sharedPageSize})
	require.NoError(t, err)
	require.Len(t, listed.Messages, 1)
	assertNamesNoOtherStation(t, listed)

	byEndpoint, err := svc.ListEndpointMessages(ctx, &pb.ListEndpointMessagesRequest{EpEui: mioty.FormatEUI64(sharedEndpoint), PageSize: sharedPageSize})
	require.NoError(t, err)
	require.Len(t, byEndpoint.Messages, 1)
	assertNamesNoOtherStation(t, byEndpoint)

	station, err := svc.ListBaseStationMessages(ctx, &pb.ListBaseStationMessagesRequest{BsEui: own, PageSize: sharedPageSize})
	require.NoError(t, err)
	require.Len(t, station.Messages, 1)
	assertNamesNoOtherStation(t, station)
	assert.Equal(t, own, station.Messages[0].BsEui)

	one, err := svc.GetBaseStationMessage(ctx, &pb.GetBaseStationMessageRequest{BsEui: own, MessageId: sharedUplinkID})
	require.NoError(t, err)
	assertNamesNoOtherStation(t, one)

	found, err := svc.SearchBaseStationMessages(ctx, &pb.SearchBaseStationMessagesRequest{BsEui: own, Query: "42", PageSize: sharedPageSize})
	require.NoError(t, err)
	require.Len(t, found.Messages, 1)
	assertNamesNoOtherStation(t, found)

	for _, format := range []string{messagesservice.ExportFormatCSV, messagesservice.ExportFormatJSON} {
		exported, err := svc.ExportBaseStationMessages(ctx, &pb.ExportBaseStationMessagesRequest{BsEui: own, Format: format})
		require.NoError(t, err)
		assert.Contains(t, string(exported.Content), sharedUplinkID)
		assert.NotContains(t, strings.ToLower(string(exported.Content)), otherStationHex, format)
	}

	stationFeed, err := svc.ListBaseStationActivity(ctx, &pb.ListBaseStationActivityRequest{BsEui: own, PageSize: sharedPageSize})
	require.NoError(t, err)
	require.Len(t, stationFeed.Items, 1)
	assertNamesNoOtherStation(t, stationFeed)

	endpointFeed, err := svc.ListEndpointActivity(ctx, &pb.ListEndpointActivityRequest{EpEui: mioty.FormatEUI64(sharedEndpoint), PageSize: sharedPageSize})
	require.NoError(t, err)
	require.Len(t, endpointFeed.Items, 1)
	assertNamesNoOtherStation(t, endpointFeed)
}

func TestUplinks_StreamsNeverNameAnotherTenantsStation(t *testing.T) {
	tenant := receiveUntil(t, func(stream *collectingStream[pb.Message]) error {
		return sharedNetworkService().StreamMessages(&pb.StreamMessagesRequest{}, stream)
	})
	require.NotEmpty(t, tenant)
	assertNamesNoOtherStation(t, tenant[0])

	station := receiveUntil(t, func(stream *collectingStream[pb.BaseStationMessage]) error {
		return sharedNetworkService().StreamBaseStationMessages(&pb.StreamBaseStationMessagesRequest{BsEui: mioty.FormatEUI64(sharedOwnBS)}, stream)
	})
	require.NotEmpty(t, station)
	assertNamesNoOtherStation(t, station[0])
}

// Another tenant's station answers exactly as a station nobody registered.
func TestUplinks_AnotherTenantsStationAnswersLikeAnUnknownOne(t *testing.T) {
	svc := sharedNetworkService()
	ctx := sharedTenantCtx()
	other := mioty.FormatEUI64(sharedOtherBS)

	listed, err := svc.ListBaseStationMessages(ctx, &pb.ListBaseStationMessagesRequest{BsEui: other, PageSize: sharedPageSize})
	require.NoError(t, err)
	assert.Empty(t, listed.Messages)
	assert.Zero(t, listed.TotalCount)

	_, err = svc.GetBaseStationMessage(ctx, &pb.GetBaseStationMessageRequest{BsEui: other, MessageId: sharedUplinkID})
	assert.Equal(t, codes.NotFound, status.Code(err))

	stats, err := svc.GetBaseStationMessageStats(ctx, &pb.GetBaseStationMessageStatsRequest{BsEui: other})
	require.NoError(t, err)
	assert.Zero(t, stats.Stats.TotalMessages)
	assert.Zero(t, stats.Stats.UniqueEndpoints)
	assert.Nil(t, stats.Stats.LastMessageAt)

	found, err := svc.SearchBaseStationMessages(ctx, &pb.SearchBaseStationMessagesRequest{BsEui: other, Query: "42", PageSize: sharedPageSize})
	require.NoError(t, err)
	assert.Empty(t, found.Messages)

	exported, err := svc.ExportBaseStationMessages(ctx, &pb.ExportBaseStationMessagesRequest{BsEui: other, Format: messagesservice.ExportFormatJSON})
	require.NoError(t, err)
	assert.JSONEq(t, `[]`, string(exported.Content))

	feed, err := svc.ListBaseStationActivity(ctx, &pb.ListBaseStationActivityRequest{BsEui: other, PageSize: sharedPageSize})
	require.NoError(t, err)
	assert.Empty(t, feed.Items)

	byFilter, err := svc.ListMessages(ctx, &pb.ListMessagesRequest{BsEui: other, PageSize: sharedPageSize})
	require.NoError(t, err)
	assert.Empty(t, byFilter.Messages)
	assert.Zero(t, byFilter.TotalCount)

	streamed := receiveUntil(t, func(stream *collectingStream[pb.BaseStationMessage]) error {
		return sharedNetworkService().StreamBaseStationMessages(&pb.StreamBaseStationMessagesRequest{BsEui: other}, stream)
	})
	assert.Empty(t, streamed)

	filtered := receiveUntil(t, func(stream *collectingStream[pb.Message]) error {
		return sharedNetworkService().StreamMessages(&pb.StreamMessagesRequest{BsEui: other}, stream)
	})
	assert.Empty(t, filtered)
}

// A stream filtered on a station streams only what that station received.
func TestStreamMessages_KeepsTheStationFilter(t *testing.T) {
	own := receiveUntil(t, func(stream *collectingStream[pb.Message]) error {
		return sharedNetworkService().StreamMessages(&pb.StreamMessagesRequest{BsEui: mioty.FormatEUI64(sharedOwnBS)}, stream)
	})
	assert.Len(t, own, 1)

	unrelated := receiveUntil(t, func(stream *collectingStream[pb.Message]) error {
		return sharedNetworkService().StreamMessages(&pb.StreamMessagesRequest{BsEui: mioty.FormatEUI64(sharedOwnBS + 1)}, stream)
	})
	assert.Empty(t, unrelated)
}

// A system administrator sees every station.
func TestUplinks_AnAdministratorSeesEveryStation(t *testing.T) {
	svc := sharedNetworkService()
	ctx := sharedAdminCtx()
	other := mioty.FormatEUI64(sharedOtherBS)

	got, err := svc.GetMessage(ctx, &pb.GetMessageRequest{Id: sharedUplinkID})
	require.NoError(t, err)
	assert.Equal(t, other, got.BsEui)
	assert.Equal(t, other, got.BaseStations[0].BsEui)

	listed, err := svc.ListBaseStationMessages(ctx, &pb.ListBaseStationMessagesRequest{BsEui: other, PageSize: sharedPageSize})
	require.NoError(t, err)
	assert.Len(t, listed.Messages, 1)
}

const sharedForeignOnlyID = "6a0f4d1e-2b3c-4d5e-8f60-718293a4b5c7"

// networkWithAForeignOnlyDouble adds an uplink of the tenant's endpoint that
// two other tenants' stations heard and the tenant's own did not: the stored
// uplink is a duplicate, the tenant's view of it a single reception.
func networkWithAForeignOnlyDouble() *sharedNetwork {
	network := newSharedNetwork()
	stored := true
	network.uplinks[0].Duplicate = &stored
	network.uplinks = append(network.uplinks, &mioty.ULDataMessage{
		ID: sharedForeignOnlyID, CommandType: mioty.CmdULData, TenantID: sharedTenant, EpEui: sharedEndpoint,
		BsEui: sharedOtherBS, OpId: 41, RxTime: time.Now().UnixNano(), StoredAt: time.Now().Add(time.Hour),
		RSSI: sharedOtherRssi, SNR: sharedOtherSnr, UserData: []byte{0x43}, Duplicate: &stored,
		BaseStations: []mioty.BaseStationReception{
			{BsEui: sharedOtherBS, Rssi: sharedOtherRssi, Snr: sharedOtherSnr},
			{BsEui: sharedOtherBS2, Rssi: sharedWeakRssi, Snr: sharedWeakSnr},
		},
	})
	return network
}

func TestUplinks_DuplicateFlagCountsOnlyWhatTheTenantSees(t *testing.T) {
	svc := serviceOver(networkWithAForeignOnlyDouble())
	ctx := sharedTenantCtx()
	own := mioty.FormatEUI64(sharedOwnBS)

	foreignOnly, err := svc.GetMessage(ctx, &pb.GetMessageRequest{Id: sharedForeignOnlyID})
	require.NoError(t, err)
	assert.False(t, foreignOnly.Duplicate, "two foreign receptions read as one")
	assert.Zero(t, foreignOnly.OpId, "the operation id of another tenant's station stays hidden")

	shared, err := svc.GetMessage(ctx, &pb.GetMessageRequest{Id: sharedUplinkID})
	require.NoError(t, err)
	assert.True(t, shared.Duplicate, "the tenant's own reception and the foreign ones are two")

	listed, err := svc.ListMessages(ctx, &pb.ListMessagesRequest{PageSize: sharedPageSize})
	require.NoError(t, err)
	flags := map[string]bool{}
	for _, message := range listed.Messages {
		flags[message.Id] = message.Duplicate
	}
	assert.Equal(t, map[string]bool{sharedUplinkID: true, sharedForeignOnlyID: false}, flags)

	station, err := svc.ListBaseStationMessages(ctx, &pb.ListBaseStationMessagesRequest{BsEui: own, PageSize: sharedPageSize})
	require.NoError(t, err)
	require.Len(t, station.Messages, 1)
	assert.True(t, station.Messages[0].Duplicate)

	feed := receiveUntil(t, func(stream *collectingStream[pb.Message]) error {
		return serviceOver(networkWithAForeignOnlyDouble()).StreamMessages(&pb.StreamMessagesRequest{}, stream)
	})
	for _, message := range feed {
		assert.Equal(t, message.Id == sharedUplinkID, message.Duplicate, message.Id)
	}

	admin, err := svc.GetMessage(sharedAdminCtx(), &pb.GetMessageRequest{Id: sharedForeignOnlyID})
	require.NoError(t, err)
	assert.True(t, admin.Duplicate, "an administrator sees the stored flag")
}

// A reading only another tenant's stations heard shows no station, signal or
// station time on any answer; the page is told so by the hidden mark.
func TestUplinks_AReadingNoOwnStationHeardIsMarkedHidden(t *testing.T) {
	network := newSharedNetwork()
	network.uplinks[0].BaseStations = network.uplinks[0].BaseStations[:2]
	network.uplinks[0].ReceivedAt = time.Now()
	svc := serviceOver(network)

	got, err := svc.GetMessage(sharedTenantCtx(), &pb.GetMessageRequest{Id: sharedUplinkID})

	require.NoError(t, err)
	assertNamesNoOtherStation(t, got)
	assert.True(t, got.ReceptionHidden)
	assert.Zero(t, got.Rssi)
	assert.Zero(t, got.Snr)
	assert.Empty(t, got.BaseStations)
	assert.NotNil(t, got.ReceivedAt, "the arrival time stays: it is the time of the reading, not of a reception")

	admin, err := svc.GetMessage(sharedAdminCtx(), &pb.GetMessageRequest{Id: sharedUplinkID})
	require.NoError(t, err)
	assert.False(t, admin.ReceptionHidden)
	assert.Equal(t, sharedOtherRssi, admin.Rssi)
}
