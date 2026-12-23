package grpc

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"google.golang.org/grpc/status"

	pb "github.com/Kiloiot/kilo-service-center/KC-Core/api/gen/kilocenter/v1"
	"github.com/Kiloiot/kilo-service-center/KC-Core/internal/services/blueprints"
	"github.com/Kiloiot/kilo-service-center/KC-Core/internal/services/grpcservices"
	grpcerrors "github.com/Kiloiot/kilo-service-center/KC-Core/pkg/grpc"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/testutil"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

type refusingBlueprints struct {
	grpcservices.BlueprintService
}

func (refusingBlueprints) GetBlueprint(context.Context, uuid.UUID) (*models.Blueprint, error) {
	return &models.Blueprint{}, nil
}

func (refusingBlueprints) CreateBlueprint(context.Context, *grpcservices.BlueprintCreateRequest) (*models.Blueprint, error) {
	return nil, blueprints.ErrBlueprintTooLarge
}

func (refusingBlueprints) UpdateBlueprint(context.Context, uuid.UUID, *grpcservices.BlueprintUpdateRequest) (*models.Blueprint, error) {
	return nil, blueprints.ErrBlueprintTooLarge
}

func (refusingBlueprints) CreateDeviceModelWithBlueprint(context.Context, *grpcservices.DeviceModelWithBlueprintRequest) (*models.DeviceModel, *models.Blueprint, error) {
	return nil, nil, blueprints.ErrBlueprintTooLarge
}

func TestSavingABlueprintTooLarge_SaysSo(t *testing.T) {
	svc := testCoreService(coreFields{blueprintSvc: refusingBlueprints{}, log: &mockLogger{}})
	ctx := testutil.TestContextWithTenant(1)
	id, spec := uuid.NewString(), []byte(`{}`)
	_, createErr := svc.CreateBlueprint(ctx, &pb.CreateBlueprintRequest{DeviceModelId: id, Name: "b", Version: "1.0", DecoderScript: spec})
	_, updateErr := svc.UpdateBlueprint(ctx, &pb.UpdateBlueprintRequest{Id: id, DecoderScript: spec})
	_, modelErr := svc.CreateDeviceModelWithBlueprint(ctx, &pb.CreateDeviceModelWithBlueprintRequest{
		ManufacturerId: id, Name: "m", Version: "1.0", DecoderScript: spec})

	for route, err := range map[string]error{"create": createErr, "update": updateErr, "with a new model": modelErr} {
		assert.Equal(t, grpcerrors.GetGRPCCode(grpcerrors.ErrTokenBlueprintTooLarge), status.Code(err), route)
		assert.Equal(t, grpcerrors.ResolveErrorMessage(grpcerrors.ErrTokenBlueprintTooLarge), status.Convert(err).Message(), route)
	}
}
