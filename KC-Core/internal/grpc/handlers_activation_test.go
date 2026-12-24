package grpc

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/wrapperspb"

	pb "github.com/Kiloiot/kilo-service-center/KC-Core/api/gen/kilocenter/v1"
	"github.com/Kiloiot/kilo-service-center/KC-Core/internal/services/activation"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

// fakeActivator answers every step with one status or error and remembers what was asked.
type fakeActivator struct {
	reached *activation.Status
	err     error
	tenants []int64
	request activation.Request
}

func (f *fakeActivator) answer(tenantID int64) (*activation.Status, error) {
	f.tenants = append(f.tenants, tenantID)
	return f.reached, f.err
}

func (f *fakeActivator) Assess(_ context.Context, tenantID int64, _ models.EUI) (*activation.Status, error) {
	return f.answer(tenantID)
}

func (f *fakeActivator) StartDraining(_ context.Context, tenantID int64, _ models.EUI, request activation.Request) (*activation.Status, error) {
	f.request = request
	return f.answer(tenantID)
}

func (f *fakeActivator) CancelDraining(_ context.Context, tenantID int64, _ models.EUI) (*activation.Status, error) {
	return f.answer(tenantID)
}

func (f *fakeActivator) Activate(_ context.Context, tenantID int64, _ models.EUI) (*activation.Status, error) {
	return f.answer(tenantID)
}

func reachedRules(rules models.RulesStatus) *activation.Status {
	return &activation.Status{
		Endpoint: &models.EndPoint{ID: 7, EUI: models.EUIFromString(matrixEndpointHex), SetupNumber: 3, SessionNumber: 2, RulesStatus: rules},
		Findings: []activation.Finding{{Code: "station_downlink", Message: "open", Blocking: true}},
	}
}

func TestActivation_StepsAreRecordedAndAnswered(t *testing.T) {
	policy := pb.UnprotectedPolicy_UNPROTECTED_POLICY_WITHHOLD
	steps := []struct {
		name    string
		reached models.RulesStatus
		call    func(*CoreService, context.Context) (*pb.EndpointActivation, error)
		event   string
	}{
		{"assessment", models.RulesPrevious, func(s *CoreService, ctx context.Context) (*pb.EndpointActivation, error) {
			return s.AssessEndpointActivation(ctx, &pb.AssessEndpointActivationRequest{EpEui: matrixEndpointHex})
		}, ""},
		{"approval", models.RulesDraining, func(s *CoreService, ctx context.Context) (*pb.EndpointActivation, error) {
			return s.StartEndpointDraining(ctx, &pb.StartEndpointDrainingRequest{
				EpEui: matrixEndpointHex, SetupNumber: 3, SessionNumber: 2, CorrectedPreAttach: wrapperspb.Bool(false), UnprotectedPolicy: policy,
			})
		}, models.EventTypeEndpointActivationApproved},
		{"withdrawal", models.RulesPrevious, func(s *CoreService, ctx context.Context) (*pb.EndpointActivation, error) {
			return s.CancelEndpointDraining(ctx, &pb.CancelEndpointDrainingRequest{EpEui: matrixEndpointHex})
		}, models.EventTypeEndpointActivationWithdrawn},
		{"switch", models.RulesActive, func(s *CoreService, ctx context.Context) (*pb.EndpointActivation, error) {
			return s.ActivateEndpoint(ctx, &pb.ActivateEndpointRequest{EpEui: matrixEndpointHex})
		}, models.EventTypeEndpointActivated},
		{"switch with open work", models.RulesDraining, func(s *CoreService, ctx context.Context) (*pb.EndpointActivation, error) {
			return s.ActivateEndpoint(ctx, &pb.ActivateEndpointRequest{EpEui: matrixEndpointHex})
		}, ""},
	}
	for _, step := range steps {
		t.Run(step.name, func(t *testing.T) {
			recorder, capture := productionRecorder(t)
			activator := &fakeActivator{reached: reachedRules(step.reached)}
			svc := testCoreService(coreFields{activator: activator, audit: recorder, log: &mockLogger{}})

			got, err := step.call(svc, keyOwnerCtx(matrixOwnerTenant))

			require.NoError(t, err)
			assert.Equal(t, []int64{matrixOwnerTenant}, activator.tenants)
			assert.Equal(t, rulesStateProto[step.reached], got.GetRulesState())
			assert.EqualValues(t, 3, got.GetSetupNumber())
			require.Len(t, got.GetFindings(), 1)
			assert.True(t, got.GetFindings()[0].GetBlocking())
			if step.event == "" {
				assert.Empty(t, capture.events)
				return
			}
			require.Len(t, capture.events, 1)
			assert.Equal(t, step.event, capture.events[0].EventType)
			assert.Equal(t, models.EventCategoryAudit, capture.events[0].Category)
			assert.Equal(t, auditTestActor, capture.events[0].UserID)
			if step.event == models.EventTypeEndpointActivationApproved {
				assert.Equal(t, auditTestActor, activator.request.ApprovedBy)
				require.NotNil(t, activator.request.CorrectedPreAttach)
				assert.False(t, *activator.request.CorrectedPreAttach)
				require.NotNil(t, activator.request.UnprotectedPolicy)
				assert.Equal(t, models.UnprotectedWithhold, *activator.request.UnprotectedPolicy)
			}
		})
	}
}

func TestActivation_RefusalsKeepTheirMeaning(t *testing.T) {
	cases := map[error]codes.Code{
		storage.ErrNotFound:            codes.NotFound,
		storage.ErrEndpointActive:      codes.FailedPrecondition,
		storage.ErrEndpointNotDraining: codes.FailedPrecondition,
		storage.ErrActivationStale:     codes.Aborted,
		activation.ErrBlocked:          codes.FailedPrecondition,
		errors.New("database down"):    codes.Internal,
	}
	for cause, want := range cases {
		recorder, capture := productionRecorder(t)
		svc := testCoreService(coreFields{activator: &fakeActivator{err: cause}, audit: recorder, log: &mockLogger{}})
		_, err := svc.ActivateEndpoint(keyOwnerCtx(matrixOwnerTenant), &pb.ActivateEndpointRequest{EpEui: matrixEndpointHex})
		assert.Equal(t, want, status.Code(err), cause.Error())
		assert.NotContains(t, status.Convert(err).Message(), "database")
		assert.Empty(t, capture.events)
	}
}

func TestActivation_IsForTheSystemAdministratorInTheirChosenTenant(t *testing.T) {
	for _, method := range []string{
		pb.CoreService_AssessEndpointActivation_FullMethodName, pb.CoreService_StartEndpointDraining_FullMethodName,
		pb.CoreService_CancelEndpointDraining_FullMethodName, pb.CoreService_ActivateEndpoint_FullMethodName,
	} {
		for _, role := range matrixRoles {
			assert.Equal(t, role.roles.Admin, admitted(t, matrixInterceptor(role.roles), method, false), "%s as %s", method, role.name)
		}
	}
	activator := &fakeActivator{reached: reachedRules(models.RulesPrevious)}
	svc := testCoreService(coreFields{activator: activator, log: &mockLogger{}})
	_, err := svc.AssessEndpointActivation(keyOwnerCtx(matrixOwnerTenant), &pb.AssessEndpointActivationRequest{EpEui: matrixEndpointHex, TenantId: "999999"})
	assert.Equal(t, codes.PermissionDenied, status.Code(err))
	assert.Empty(t, activator.tenants)
}
