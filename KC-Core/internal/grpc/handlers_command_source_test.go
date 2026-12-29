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
	"github.com/Kiloiot/kilo-service-center/KC-Core/internal/services/commandsource"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

const (
	sourceTestCenter     = "70B3D59CD0000001"
	sourceTestLastNumber = 41
)

// fakeSourceDecider answers every decision with one result or error and remembers what was asked.
type fakeSourceDecider struct {
	decided *models.CommandSource
	err     error
	tenants []int64
	request commandsource.Request
}

func (f *fakeSourceDecider) Set(_ context.Context, tenantID int64, _ models.EUI, request commandsource.Request) (*models.CommandSource, error) {
	f.tenants = append(f.tenants, tenantID)
	f.request = request
	return f.decided, f.err
}

func TestSetCommandSource_RecordsTheDecisionAndTheNamesOnly(t *testing.T) {
	center := models.EUIFromString(sourceTestCenter)
	decider := &fakeSourceDecider{decided: &models.CommandSource{
		EndpointID: 7, Type: models.SourceApplicationCenter, ACEUI: center[:], Revision: 2,
	}}
	recorder, capture := productionRecorder(t)
	svc := testCoreService(coreFields{commandSources: decider, audit: recorder, log: &mockLogger{}})
	lastUsed := uint32(sourceTestLastNumber)

	got, err := svc.SetCommandSource(keyOwnerCtx(matrixOwnerTenant), &pb.SetCommandSourceRequest{
		EpEui: matrixEndpointHex, Source: pb.CommandSourceType_COMMAND_SOURCE_TYPE_APPLICATION_CENTER,
		AcEui: sourceTestCenter, LastUsedNumber: wrapperspb.UInt32(lastUsed),
	})

	require.NoError(t, err)
	assert.Equal(t, pb.CommandSourceType_COMMAND_SOURCE_TYPE_APPLICATION_CENTER, got.GetSource())
	assert.EqualValues(t, 2, got.GetRevision())
	assert.Equal(t, sourceTestCenter, got.GetAcEui())
	assert.Equal(t, []int64{matrixOwnerTenant}, decider.tenants, "the company comes from the session")
	assert.Equal(t, models.SourceApplicationCenter, decider.request.Type)
	require.NotNil(t, decider.request.LastUsedNumber)
	assert.EqualValues(t, sourceTestLastNumber, *decider.request.LastUsedNumber)
	require.Len(t, capture.events, 1)
	assert.Equal(t, models.EventTypeEndpointCommandSourceSet, capture.events[0].EventType)
	assert.NotContains(t, capture.events[0].Description, "key")
	assert.EqualValues(t, sourceTestLastNumber, capture.events[0].Details[models.EventDetailKeyLastUsedNumber], "the audit names the number the decision relies on")
}

func TestSetCommandSource_RefusalsKeepTheirAnswers(t *testing.T) {
	cases := map[error]codes.Code{
		storage.ErrNotFound:            codes.NotFound,
		commandsource.ErrInvalidSource: codes.InvalidArgument,
		storage.ErrNoKeyFingerprint:    codes.FailedPrecondition,
		storage.ErrCounterBelowLast:    codes.FailedPrecondition,
		errors.New("database down"):    codes.Internal,
	}
	for cause, want := range cases {
		recorder, capture := productionRecorder(t)
		svc := testCoreService(coreFields{commandSources: &fakeSourceDecider{err: cause}, audit: recorder, log: &mockLogger{}})
		_, err := svc.SetCommandSource(keyOwnerCtx(matrixOwnerTenant), &pb.SetCommandSourceRequest{
			EpEui: matrixEndpointHex, Source: pb.CommandSourceType_COMMAND_SOURCE_TYPE_KILOCENTER,
		})
		assert.Equal(t, want, status.Code(err), cause.Error())
		assert.NotContains(t, status.Convert(err).Message(), "database")
		assert.Empty(t, capture.events, "a refused decision leaves no audit event")
	}
}

func TestSetCommandSource_IsForEndpointManagersInTheirOwnCompany(t *testing.T) {
	for _, role := range matrixRoles {
		want := role.roles.Admin || role.roles.EndpointManager
		assert.Equal(t, want, admitted(t, matrixInterceptor(role.roles), pb.CoreService_SetCommandSource_FullMethodName, false), role.name)
	}
	decider := &fakeSourceDecider{decided: &models.CommandSource{Type: models.SourceKiloCenter}}
	svc := testCoreService(coreFields{commandSources: decider, log: &mockLogger{}})

	_, err := svc.SetCommandSource(keyOwnerCtx(matrixOwnerTenant), &pb.SetCommandSourceRequest{
		EpEui: matrixEndpointHex, TenantId: "999999", Source: pb.CommandSourceType_COMMAND_SOURCE_TYPE_KILOCENTER,
	})

	assert.Equal(t, codes.PermissionDenied, status.Code(err), "another company's tenant id is refused")
	assert.Empty(t, decider.tenants)
}
