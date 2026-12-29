package grpc

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/fieldmaskpb"
	"google.golang.org/protobuf/types/known/wrapperspb"

	pb "github.com/Kiloiot/kilo-service-center/KC-Core/api/gen/kilocenter/v1"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/authz"
	grpcerrors "github.com/Kiloiot/kilo-service-center/KC-Core/pkg/grpc"
	kcerrors "github.com/Kiloiot/kilo-service-center/KC-DB/common/errors"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

const (
	// noStationLimit is a deployment without a limit on stations.
	noStationLimit      = 0
	registrationEUI     = "70b3d59cd0000001"
	registrationStation = "Roof station"
	registrationLimit   = 7
)

// registrationStations answers creates, lookups and counts as a test scripts them.
type registrationStations struct {
	mockBasestationSvcIsolation
	createErr  error
	owned      *models.BaseStation
	held       int64
	created    []*models.BaseStation
	updatedTo  []*models.BaseStation
	updateEUIE error
}

func (r *registrationStations) Create(_ context.Context, bs *models.BaseStation) (*models.BaseStation, error) {
	if r.createErr != nil {
		return nil, r.createErr
	}
	r.created = append(r.created, bs)
	return bs, nil
}

func (r *registrationStations) GetByEUI(_ context.Context, _ []byte, _ int64) (*models.BaseStation, error) {
	if r.owned == nil {
		return nil, storage.ErrNotFound
	}
	copied := *r.owned
	return &copied, nil
}

func (r *registrationStations) Update(_ context.Context, bs *models.BaseStation) (*models.BaseStation, error) {
	r.updatedTo = append(r.updatedTo, bs)
	return bs, nil
}

func (r *registrationStations) List(_ context.Context, _ int64, _, _ int) ([]*models.BaseStation, int64, error) {
	return nil, r.held, nil
}

func (r *registrationStations) UpdateEUI(_ context.Context, _ int64, _, _ []byte) (*models.BaseStation, error) {
	return nil, r.updateEUIE
}

func registrationService(stations *registrationStations) *CoreService {
	svc := testCoreService(coreFields{basestationSvc: stations, log: &mockLogger{}})
	svc.stationLimit = registrationLimit
	return svc
}

func administratorContext() context.Context {
	return authz.WithRoles(contextForTenant(testOwnerTenant), authz.Roles{Admin: true})
}

func createStation(ctx context.Context, svc *CoreService, name string) error {
	_, err := svc.CreateBaseStation(ctx, &pb.CreateBaseStationRequest{Basestation: &pb.BaseStation{BsEui: registrationEUI, Name: name}})
	return err
}

func TestBaseStation_ANameWithNothingVisibleIsRefusedAtCreate(t *testing.T) {
	for _, name := range []string{"", "   ", "\t\n", "\u200b\u200b", "\u2060 \u00ad"} {
		stations := &registrationStations{}
		err := createStation(contextForTenant(testOwnerTenant), registrationService(stations), name)

		assertCode(t, err, grpcerrors.ErrTokenBaseStationNameRequired)
		assert.Empty(t, stations.created, "name %q", name)
	}
}

func TestBaseStation_ANameWithAVisibleCharacterIsAccepted(t *testing.T) {
	stations := &registrationStations{}

	require.NoError(t, createStation(contextForTenant(testOwnerTenant), registrationService(stations), " \u200bA "))
	assert.Len(t, stations.created, 1)
}

func TestBaseStation_ALocationOnlyEditKeepsTheName(t *testing.T) {
	stations := &registrationStations{owned: &models.BaseStation{Name: registrationStation, TenantID: testOwnerTenant}}
	svc := registrationService(stations)

	_, err := svc.UpdateBaseStation(contextForTenant(testOwnerTenant), &pb.UpdateBaseStationRequest{
		Basestation: &pb.BaseStation{BsEui: registrationEUI, Name: "", Latitude: wrapperspb.Double(48.1), Longitude: wrapperspb.Double(11.5)},
		UpdateMask:  &fieldmaskpb.FieldMask{Paths: []string{"latitude", "longitude"}},
	})

	require.NoError(t, err)
	require.Len(t, stations.updatedTo, 1)
	assert.Equal(t, registrationStation, stations.updatedTo[0].Name)
}

func TestBaseStation_ABlankOrInvisibleRenameIsRefused(t *testing.T) {
	for _, name := range []string{"", "  ", "\u200b"} {
		stations := &registrationStations{owned: &models.BaseStation{Name: registrationStation, TenantID: testOwnerTenant}}

		_, err := registrationService(stations).UpdateBaseStation(contextForTenant(testOwnerTenant), &pb.UpdateBaseStationRequest{
			Basestation: &pb.BaseStation{BsEui: registrationEUI, Name: name},
			UpdateMask:  &fieldmaskpb.FieldMask{Paths: []string{"name"}},
		})

		assertCode(t, err, grpcerrors.ErrTokenBaseStationNameRequired)
		assert.Empty(t, stations.updatedTo, "name %q", name)
	}
}

func TestBaseStation_ANumberTakenByAnotherCompanyIsNeutralForACompanyAndNamedForAnAdministrator(t *testing.T) {
	taken := &registrationStations{createErr: kcerrors.ErrDuplicate}

	err := createStation(contextForTenant(testOwnerTenant), registrationService(taken), registrationStation)
	assertCode(t, err, grpcerrors.ErrTokenBaseStationEUIUnavailable)
	assert.NotContains(t, status.Convert(err).Message(), "company")

	err = createStation(administratorContext(), registrationService(taken), registrationStation)
	assertCode(t, err, grpcerrors.ErrTokenBaseStationEUIOtherCompany)
}

func TestBaseStation_ANumberTheCompanyAlreadyHoldsKeepsItsOwnAnswer(t *testing.T) {
	held := &registrationStations{createErr: kcerrors.ErrDuplicate, owned: &models.BaseStation{TenantID: testOwnerTenant}}

	err := createStation(contextForTenant(testOwnerTenant), registrationService(held), registrationStation)

	assertCode(t, err, grpcerrors.ErrTokenBaseStationEUIExists)
}

func TestBaseStation_ANumberChangeToAnotherCompanysNumberIsNeutral(t *testing.T) {
	stations := &registrationStations{updateEUIE: storage.ErrAlreadyExists}

	_, err := registrationService(stations).UpdateBaseStationEui(contextForTenant(testOwnerTenant),
		&pb.UpdateBaseStationEuiRequest{BsEui: euiChangeOldEui, NewBsEui: registrationEUI})

	assertCode(t, err, grpcerrors.ErrTokenBaseStationEUIUnavailable)
}

func TestBaseStation_ReachingTheLimitIsRefusedWithResourceExhausted(t *testing.T) {
	stations := &registrationStations{createErr: storage.ErrStationLimitReached}

	err := createStation(contextForTenant(testOwnerTenant), registrationService(stations), registrationStation)

	assertCode(t, err, grpcerrors.ErrTokenBaseStationLimitReached)
	assert.Equal(t, codes.ResourceExhausted, status.Code(err))
}

func TestBaseStation_TheListShowsTheCountAndTheLimit(t *testing.T) {
	stations := &registrationStations{held: 9}

	resp, err := registrationService(stations).ListBaseStations(contextForTenant(testOwnerTenant), &pb.ListBaseStationsRequest{})

	require.NoError(t, err)
	assert.EqualValues(t, 9, resp.TotalCount, "a company above its limit keeps and sees all its stations")
	assert.EqualValues(t, registrationLimit, resp.StationLimit)
}

func TestBaseStation_ANotLimitedDeploymentListsLimitZero(t *testing.T) {
	svc := registrationService(&registrationStations{})
	svc.stationLimit = noStationLimit

	resp, err := svc.ListBaseStations(contextForTenant(testOwnerTenant), &pb.ListBaseStationsRequest{})

	require.NoError(t, err)
	assert.Zero(t, resp.StationLimit)
}

func TestHasVisibleCharacter(t *testing.T) {
	assert.False(t, hasVisibleCharacter(""))
	assert.False(t, hasVisibleCharacter(" \u00a0\u200b\u200d\ufeff"))
	assert.True(t, hasVisibleCharacter("-"))
	assert.True(t, hasVisibleCharacter("\u200bÄ"))
}
