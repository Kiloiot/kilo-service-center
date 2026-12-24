package grpc

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	pb "github.com/Kiloiot/kilo-service-center/KC-Core/api/gen/kilocenter/v1"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/logger"
	"github.com/Kiloiot/kilo-service-center/KC-DB/common/validation"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/mioty"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

const radioServingStation = uint64(0x70B3D59CD00009E6)

// servingStationAt answers one serving station per tenant, or none.
type servingStationAt struct {
	tenant  int64
	station uint64
	err     error
}

func (s servingStationAt) ServingStation(_ context.Context, tenantID int64, _ uint64) (uint64, bool, error) {
	if s.err != nil {
		return 0, false, s.err
	}
	if tenantID != s.tenant || s.station == 0 {
		return 0, false, nil
	}
	return s.station, true, nil
}

func radioEndpointService() *mockEndpointSvcIsolation {
	return &mockEndpointSvcIsolation{
		getByEUIFunc: func(_ context.Context, _ []byte, tenantID int64) (*models.EndPoint, error) {
			return &models.EndPoint{TenantID: tenantID, EUI: models.EUIFromString(testActiveEpEui)}, nil
		},
	}
}

// lastReadingsOf answers the newest reading of each endpoint as a test scripts it.
type lastReadingsOf map[uint64]*mioty.ULDataMessage

func (l lastReadingsOf) LatestReadings(context.Context, int64, []uint64) (map[uint64]*mioty.ULDataMessage, error) {
	return l, nil
}

func getRadioEndpoint(t *testing.T, endpoints *mockEndpointSvcIsolation, serving servingStationAt, readings EndpointLastReadings) *pb.EndPoint {
	t.Helper()
	svc := testCoreService(coreFields{endpointSvc: endpoints, log: logger.NewNop()})
	svc.servingStations = serving
	svc.lastReadings = readings
	resp, err := svc.GetEndPoint(contextForTenant(testOwnerTenant), &pb.GetEndPointRequest{EpEui: testActiveEpEui})
	require.NoError(t, err)
	return resp
}

var radioEpEui = func() uint64 { eui, _ := validation.ParseEUI(testActiveEpEui); return eui }()

// An endpoint's detail carries the signal of the newest reading an own station
// heard with its arrival time, and the station a downlink queued now would go to.
func TestGetEndPoint_ReportsTheOwnSignalWithItsDateAndTheServingStation(t *testing.T) {
	eqSnr := 14.0
	arrived := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	readings := lastReadingsOf{radioEpEui: {RSSI: -97.5, SNR: 12.25, EqSnr: &eqSnr, ReceivedAt: arrived}}

	resp := getRadioEndpoint(t, radioEndpointService(), servingStationAt{tenant: testOwnerTenant, station: radioServingStation}, readings)

	require.NotNil(t, resp.LastRssi)
	assert.InDelta(t, -97.5, resp.LastRssi.GetValue(), 0)
	assert.InDelta(t, 12.25, resp.LastSnr.GetValue(), 0)
	assert.InDelta(t, eqSnr, resp.LastEqSnr.GetValue(), 0)
	assert.True(t, arrived.Equal(resp.LastSignalAt.AsTime()), "the signal comes with the date of its own reading")
	assert.Equal(t, "70B3D59CD00009E6", resp.ServingBsEui)
}

// A real zero signal stays zero, not absent.
func TestGetEndPoint_ARealZeroSignalStaysZero(t *testing.T) {
	readings := lastReadingsOf{radioEpEui: {RSSI: 0, SNR: 0, ReceivedAt: time.Unix(1, 0)}}

	resp := getRadioEndpoint(t, radioEndpointService(), servingStationAt{}, readings)

	require.NotNil(t, resp.LastRssi)
	assert.Zero(t, resp.LastRssi.GetValue())
	require.NotNil(t, resp.LastSnr)
	assert.Zero(t, resp.LastSnr.GetValue())
	assert.Nil(t, resp.LastEqSnr)
}

// An endpoint no own station heard, and one served by no station, carries neither.
func TestGetEndPoint_OfAnEndpointNoOwnStationHeardHasNoSignalDateOrStation(t *testing.T) {
	resp := getRadioEndpoint(t, radioEndpointService(), servingStationAt{tenant: testOwnerTenant}, lastReadingsOf{})

	assert.Nil(t, resp.LastRssi)
	assert.Nil(t, resp.LastSnr)
	assert.Nil(t, resp.LastEqSnr)
	assert.Nil(t, resp.LastSignalAt)
	assert.Empty(t, resp.ServingBsEui)
}

// The stored last-signal columns of the endpoint are never what the answer shows.
func TestGetEndPoint_NeverShowsTheStoredLastSignalColumns(t *testing.T) {
	rssi, snr := -50.0, 30.0
	endpoints := &mockEndpointSvcIsolation{
		getByEUIFunc: func(_ context.Context, _ []byte, tenantID int64) (*models.EndPoint, error) {
			return &models.EndPoint{TenantID: tenantID, EUI: models.EUIFromString(testActiveEpEui), LastRSSI: &rssi, LastSNR: &snr}, nil
		},
	}

	resp := getRadioEndpoint(t, endpoints, servingStationAt{}, lastReadingsOf{})

	assert.Nil(t, resp.LastRssi, "the columns may come from a station of another company")
	assert.Nil(t, resp.LastSnr)
}

// A failed serving-station lookup leaves the station out; the endpoint is still read.
func TestGetEndPoint_ReadsTheEndpointWhenTheServingStationLookupFails(t *testing.T) {
	resp := getRadioEndpoint(t, radioEndpointService(),
		servingStationAt{tenant: testOwnerTenant, err: errors.New("location unavailable")}, lastReadingsOf{})

	assert.Empty(t, resp.ServingBsEui)
}
