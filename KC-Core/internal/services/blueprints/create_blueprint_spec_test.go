package blueprints

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/Kiloiot/kilo-service-center/KC-Core/internal/services/grpcservices"
	blueprintconstants "github.com/Kiloiot/kilo-service-center/KC-Core/pkg/blueprint"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/testutil"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
	"github.com/google/uuid"
)

// TC-CM-105: CreateBlueprint keeps its JSON-only check; the decoder's check is not applied here.
func TestCreateBlueprint_AcceptsASpecTheDecoderRefuses(t *testing.T) {
	modelID := uuid.New()
	spec := json.RawMessage(`{"version":"1.0","typeEui":"70B3D59CD0000095"}`)
	dmRepo := &mockDeviceModelRepository{
		getByIDFn: func(_ context.Context, _ int64, _ uuid.UUID) (*models.DeviceModel, error) {
			return &models.DeviceModel{ID: modelID}, nil
		},
	}
	var stored *models.BlueprintCreateParams
	bpRepo := &mockBlueprintRepository{
		createFn: func(_ context.Context, p *models.BlueprintCreateParams) (*models.Blueprint, error) {
			stored = p
			return &models.Blueprint{ID: uuid.New()}, nil
		},
	}
	svc := New(&mockManufacturerRepository{}, dmRepo, bpRepo, 1, nil, &testLogger{}, &mockTxRunner{}, nil)

	if _, err := svc.CreateBlueprint(testutil.TestContext(), &grpcservices.BlueprintCreateRequest{
		DeviceModelID: modelID, Version: "1.0", SpecJSON: spec,
	}); err != nil {
		t.Fatalf("CreateBlueprint refused a specification without uplink and downlink: %v", err)
	}
	if stored == nil || string(stored.SpecJSON) != string(spec) {
		t.Fatalf("the specification was not stored as sent: %+v", stored)
	}
}

func TestEverySaveRefusesABlueprintTooLargeToStore(t *testing.T) {
	id := uuid.New()
	manufacturers := &mockManufacturerRepository{
		getByIDFn: func(context.Context, int64, uuid.UUID) (*models.Manufacturer, error) {
			return &models.Manufacturer{ID: id}, nil
		},
	}
	deviceModels := &mockDeviceModelRepository{
		getByIDFn: func(context.Context, int64, uuid.UUID) (*models.DeviceModel, error) {
			return &models.DeviceModel{ID: id}, nil
		},
	}
	stored := &mockBlueprintRepository{
		getByIDFn: func(context.Context, int64, uuid.UUID) (*models.Blueprint, error) {
			return &models.Blueprint{ID: id}, nil
		},
	}
	svc := New(manufacturers, deviceModels, stored, 1, nil, &testLogger{}, &mockTxRunner{}, nil)
	saves := map[string]func(spec json.RawMessage) error{
		"create": func(spec json.RawMessage) error {
			_, err := svc.CreateBlueprint(testutil.TestContext(), &grpcservices.BlueprintCreateRequest{DeviceModelID: id, Version: "1.0", SpecJSON: spec})
			return err
		},
		"update": func(spec json.RawMessage) error {
			_, err := svc.UpdateBlueprint(testutil.TestContext(), id, &grpcservices.BlueprintUpdateRequest{SpecJSON: spec})
			return err
		},
		"with a new model": func(spec json.RawMessage) error {
			_, _, err := svc.CreateDeviceModelWithBlueprint(testutil.TestContext(), &grpcservices.DeviceModelWithBlueprintRequest{
				ManufacturerID: id, Name: "model", Version: "1.0", DecoderScript: spec})
			return err
		},
	}
	specs := map[string]string{
		"long":               `{"version":"1.0","typeEui":"70B3D59CD0000095"}` + strings.Repeat(" ", blueprintconstants.MaxSpecBytes),
		"long once restored": `{"version":"1.0","typeEui":"70B3D59CD0000095","note":1e100000}`,
	}
	for route, save := range saves {
		for size, spec := range specs {
			if err := save(json.RawMessage(spec)); !errors.Is(err, ErrBlueprintTooLarge) {
				t.Errorf("%s, %s: error = %v, want %v", route, size, err, ErrBlueprintTooLarge)
			}
		}
	}
}
