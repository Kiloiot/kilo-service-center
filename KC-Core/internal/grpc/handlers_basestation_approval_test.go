package grpc

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	pb "github.com/Kiloiot/kilo-service-center/KC-Core/api/gen/kilocenter/v1"
	"github.com/Kiloiot/kilo-service-center/KC-Core/internal/services/grpcservices"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/authz"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/testutil"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

// approvalStation is the one base station, of another tenant than the
// caller's, whose shared network approval the tests set.
type approvalStation struct {
	grpcservices.BaseStationService
	station *models.BaseStation
	calls   []bool
	err     error
}

func (a *approvalStation) SetNetworkApproval(_ context.Context, eui []byte, approved bool) (*models.BaseStation, bool, error) {
	if a.station == nil || models.EUI(eui) != a.station.EUI {
		return nil, false, storage.ErrNotFound
	}
	if a.err != nil {
		return nil, false, a.err
	}
	a.calls = append(a.calls, approved)
	changed := a.station.IsNetworkApproved != approved
	a.station.IsNetworkApproved = approved
	clone := *a.station
	return &clone, changed, nil
}

func newApprovalStation() *approvalStation {
	return &approvalStation{station: &models.BaseStation{ID: 61, EUI: models.EUIFromString(matrixStationHex), TenantID: matrixOtherTenant}}
}

func approve(svc *CoreService, approved bool) func(context.Context, interface{}) (interface{}, error) {
	return func(ctx context.Context, _ interface{}) (interface{}, error) {
		return svc.SetBaseStationNetworkApproval(ctx, &pb.SetBaseStationNetworkApprovalRequest{BsEui: matrixStationHex, Approved: approved})
	}
}

// Only a system administrator sets a station's shared network approval: no
// organization role and no service account can, the station's own base
// station managers included, and a refused call changes nothing.
func TestSetBaseStationNetworkApproval_OnlyAnAdministratorMaySetIt(t *testing.T) {
	for _, role := range matrixRoles {
		t.Run(role.name, func(t *testing.T) {
			stations := newApprovalStation()
			svc := testCoreService(coreFields{basestationSvc: stations, log: &mockLogger{}})
			ctx := testutil.TestContextWithTenant(matrixOtherTenant)

			resp, err := callThrough(ctx, role.roles, pb.CoreService_SetBaseStationNetworkApproval_FullMethodName, approve(svc, true))

			if role.roles.Admin {
				require.NoError(t, err)
				assert.True(t, resp.(*pb.BaseStation).GetIsNetworkApproved())
				assert.Equal(t, []bool{true}, stations.calls)
				return
			}
			assert.Equal(t, codes.PermissionDenied, status.Code(err))
			assert.Nil(t, resp)
			assert.Empty(t, stations.calls)
			assert.False(t, stations.station.IsNetworkApproved)
		})
	}
}

// An administrator acting in their own organization approves a station of
// any tenant; the change is recorded under the station's tenant, whose
// members see it, and an unchanged approval records nothing.
func TestSetBaseStationNetworkApproval_RecordsTheChangeUnderTheStationsTenant(t *testing.T) {
	stations := newApprovalStation()
	recorder := &captureAuditRecorder{}
	svc := testCoreService(coreFields{basestationSvc: stations, audit: recorder, log: &mockLogger{}})
	ctx := testutil.TestContextWithTenant(matrixOwnerTenant)

	_, err := callThrough(ctx, authz.AllRoles, pb.CoreService_SetBaseStationNetworkApproval_FullMethodName, approve(svc, true))
	require.NoError(t, err)
	require.Len(t, recorder.events, 1)
	event := recorder.events[0]
	assert.Equal(t, matrixOtherTenant, event.TenantID)
	assert.Equal(t, models.EventTypeBSNetworkApprovalChanged, event.EventType)
	assert.Equal(t, true, event.Details[models.EventDetailKeyNetworkApproved])
	assert.Equal(t, stations.station.ID, *event.BaseStationID)

	_, err = callThrough(ctx, authz.AllRoles, pb.CoreService_SetBaseStationNetworkApproval_FullMethodName, approve(svc, true))
	require.NoError(t, err)
	assert.Len(t, recorder.events, 1, "approving an approved station records nothing")

	resp, err := callThrough(ctx, authz.AllRoles, pb.CoreService_SetBaseStationNetworkApproval_FullMethodName, approve(svc, false))
	require.NoError(t, err)
	assert.False(t, resp.(*pb.BaseStation).GetIsNetworkApproved())
	require.Len(t, recorder.events, 2)
	assert.Equal(t, false, recorder.events[1].Details[models.EventDetailKeyNetworkApproved])
}

func TestSetBaseStationNetworkApproval_RefusesAMissingOrMalformedStation(t *testing.T) {
	svc := testCoreService(coreFields{basestationSvc: newApprovalStation(), log: &mockLogger{}})
	ctx := testutil.TestContextWithTenant(matrixOwnerTenant)

	for eui, code := range map[string]codes.Code{
		"":                 codes.InvalidArgument,
		"not-an-eui":       codes.InvalidArgument,
		"70B3D59CD00009E7": codes.NotFound,
	} {
		_, err := svc.SetBaseStationNetworkApproval(ctx, &pb.SetBaseStationNetworkApprovalRequest{BsEui: eui, Approved: true})
		assert.Equal(t, code, status.Code(err), "bs_eui %q", eui)
	}
}

// A station that has no certificate yet cannot be approved: the first
// certificate naming its EUI would become the approved one. The refusal says
// what to do, and nothing is recorded.
func TestSetBaseStationNetworkApproval_RefusesAStationWithoutACertificate(t *testing.T) {
	station := newApprovalStation()
	station.err = storage.ErrStationCertificateMissing
	svc := testCoreService(coreFields{basestationSvc: station, log: &mockLogger{}})

	_, err := svc.SetBaseStationNetworkApproval(testutil.TestContextWithTenant(matrixOwnerTenant),
		&pb.SetBaseStationNetworkApprovalRequest{BsEui: matrixStationHex, Approved: true})

	assert.Equal(t, codes.FailedPrecondition, status.Code(err))
	assert.Contains(t, status.Convert(err).Message(), "no certificate yet")
}

// The base station message reports the approval the station holds.
func TestBaseStationToProto_ReportsTheNetworkApproval(t *testing.T) {
	for _, approved := range []bool{true, false} {
		converted, err := baseStationToProto(&models.BaseStation{EUI: models.EUIFromString(matrixStationHex), IsNetworkApproved: approved})
		require.NoError(t, err)
		assert.Equal(t, approved, converted.GetIsNetworkApproved())
	}
}
