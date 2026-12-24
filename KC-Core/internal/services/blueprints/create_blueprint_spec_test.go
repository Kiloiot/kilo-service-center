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

func TestCreateBlueprint_RefusesASpecTheDecoderRefuses(t *testing.T) {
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

	_, err := svc.CreateBlueprint(testutil.TestContext(), &grpcservices.BlueprintCreateRequest{
		DeviceModelID: modelID, Version: "1.0", SpecJSON: spec,
	})
	if !errors.Is(err, ErrSpecRefused) {
		t.Fatalf("CreateBlueprint error = %v, want a refused specification", err)
	}
	if stored != nil {
		t.Fatalf("a refused specification was stored: %+v", stored)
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

func TestEverySaveRefusesASpecTheDecoderRefusesAndKeepsTheOldOne(t *testing.T) {
	id := uuid.New()
	var written int
	svc := New(
		&mockManufacturerRepository{getByIDFn: func(context.Context, int64, uuid.UUID) (*models.Manufacturer, error) {
			return &models.Manufacturer{ID: id}, nil
		}},
		&mockDeviceModelRepository{getByIDFn: func(context.Context, int64, uuid.UUID) (*models.DeviceModel, error) {
			return &models.DeviceModel{ID: id}, nil
		}},
		&mockBlueprintRepository{
			getByIDFn: func(context.Context, int64, uuid.UUID) (*models.Blueprint, error) {
				return &models.Blueprint{ID: id}, nil
			},
			createFn: func(context.Context, *models.BlueprintCreateParams) (*models.Blueprint, error) {
				written++
				return &models.Blueprint{ID: id}, nil
			},
		},
		1, nil, &testLogger{}, &mockTxRunner{}, nil)
	refused := json.RawMessage(`{"version":"1.0","typeEui":"70B3D59CD0000095"}`)

	_, create := svc.CreateBlueprint(testutil.TestContext(), &grpcservices.BlueprintCreateRequest{DeviceModelID: id, Version: "1.0", SpecJSON: refused})
	_, update := svc.UpdateBlueprint(testutil.TestContext(), id, &grpcservices.BlueprintUpdateRequest{SpecJSON: refused})
	_, _, withModel := svc.CreateDeviceModelWithBlueprint(testutil.TestContext(), &grpcservices.DeviceModelWithBlueprintRequest{
		ManufacturerID: id, Name: "model", Version: "1.0", DecoderScript: refused})

	for route, err := range map[string]error{"create": create, "update": update, "with a new model": withModel} {
		if !errors.Is(err, ErrSpecRefused) {
			t.Errorf("%s: error = %v, want a refused specification", route, err)
		}
	}
	if written != 0 {
		t.Errorf("%d writes reached the store, want none", written)
	}
}

// A formula that can never be calculated would fail every reading, so no
// route that stores a definition keeps one.
func TestEverySaveRefusesAFormulaThatCanNeverBeCalculated(t *testing.T) {
	id := uuid.New()
	var written int
	svc := New(
		&mockManufacturerRepository{getByIDFn: func(context.Context, int64, uuid.UUID) (*models.Manufacturer, error) {
			return &models.Manufacturer{ID: id}, nil
		}},
		&mockDeviceModelRepository{getByIDFn: func(context.Context, int64, uuid.UUID) (*models.DeviceModel, error) {
			return &models.DeviceModel{ID: id}, nil
		}},
		&mockBlueprintRepository{
			getByIDFn: func(context.Context, int64, uuid.UUID) (*models.Blueprint, error) {
				return &models.Blueprint{ID: id}, nil
			},
			createFn: func(context.Context, *models.BlueprintCreateParams) (*models.Blueprint, error) {
				written++
				return &models.Blueprint{ID: id}, nil
			},
		},
		1, nil, &testLogger{}, &mockTxRunner{}, nil)
	never := json.RawMessage(`{"version":"1.0","typeEui":"70B3D59CD0000095","uplink":[{"id":2,"payload":[{"name":"t","size":8,"type":"uint","func":"$+"}]}]}`)

	_, create := svc.CreateBlueprint(testutil.TestContext(), &grpcservices.BlueprintCreateRequest{DeviceModelID: id, Version: "1.0", SpecJSON: never})
	_, update := svc.UpdateBlueprint(testutil.TestContext(), id, &grpcservices.BlueprintUpdateRequest{SpecJSON: never})
	_, _, withModel := svc.CreateDeviceModelWithBlueprint(testutil.TestContext(), &grpcservices.DeviceModelWithBlueprintRequest{
		ManufacturerID: id, Name: "model", Version: "1.0", DecoderScript: never})

	for route, err := range map[string]error{"create": create, "new version": update, "with a new model": withModel} {
		if !errors.Is(err, ErrSpecRefused) {
			t.Errorf("%s: error = %v, want a refused specification", route, err)
		} else if !strings.Contains(err.Error(), "format 2") || !strings.Contains(err.Error(), "t") {
			t.Errorf("%s: %v does not name the format and the field", route, err)
		}
	}
	if written != 0 {
		t.Errorf("%d writes reached the store, want none", written)
	}
}
