package grpc

import (
	"testing"

	"github.com/stretchr/testify/assert"

	pb "github.com/Kiloiot/kilo-service-center/KC-Core/api/gen/kilocenter/v1"
	grpcerrors "github.com/Kiloiot/kilo-service-center/KC-Core/pkg/grpc"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/stationview"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/mioty"
)

// The EUI another tenant's station is named by on the wire belongs to no
// station, so none can be registered or renamed to it.
func TestBaseStation_TheStandInEUICannotBeRegistered(t *testing.T) {
	stations := &renamedBaseStations{}
	svc := testCoreService(coreFields{basestationSvc: stations, log: &mockLogger{}})
	standIn := mioty.FormatEUI64(stationview.StandInStation)

	_, err := svc.CreateBaseStation(contextForTenant(testOwnerTenant), &pb.CreateBaseStationRequest{Basestation: &pb.BaseStation{BsEui: standIn, Name: "roof"}})
	assertCode(t, err, grpcerrors.ErrTokenInvalidBasestationEUIFormat)

	_, err = svc.UpdateBaseStationEui(contextForTenant(testOwnerTenant), &pb.UpdateBaseStationEuiRequest{BsEui: euiChangeOldEui, NewBsEui: standIn})
	assertCode(t, err, grpcerrors.ErrTokenInvalidBasestationEUIFormat)
	assert.Empty(t, stations.capturedTenantIDs, "nothing was registered")
}
