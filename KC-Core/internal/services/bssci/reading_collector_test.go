package bssciservices

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	bpdecoder "github.com/Kiloiot/kilo-service-center/KC-Core/internal/services/bssci/blueprint"
	pkgblueprint "github.com/Kiloiot/kilo-service-center/KC-Core/pkg/blueprint"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/bssci"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/logger"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/testutil"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

var errCatalogDown = errors.New("catalog down")

type failingDefinitions struct{}

func (failingDefinitions) ResolveForReading(context.Context, int64, *models.EndPoint) (*models.Blueprint, error) {
	return nil, errCatalogDown
}

func (failingDefinitions) GetEndpointCalibration(context.Context, int64, *models.EndPoint) map[string]interface{} {
	return nil
}

type arrivalCounter struct{ arrivals int }

func (a *arrivalCounter) PinnedDefinition(context.Context, models.TransmissionKey) (*models.DefinitionSnapshot, error) {
	return nil, nil
}

func (a *arrivalCounter) Arrive(context.Context, *models.UplinkCopy, *models.DefinitionSnapshot) (*models.ArrivalResult, error) {
	a.arrivals++
	return &models.ArrivalResult{}, nil
}

func TestReadingCollector_AFailedReadOfTheDefinitionStoresNothingAndGivesNoSuccess(t *testing.T) {
	store := &arrivalCounter{}
	collector := NewReadingCollector(store, noopChecker{}, failingDefinitions{}, nil, logger.NewNop())

	_, err := collector.Collect(&bssci.UplinkPayload{UserData: []byte{1}}, bssci.UplinkIngestOptions{}, &UplinkOwner{Ctx: testutil.TestContext()},
		&models.EndPoint{ID: 1})

	require.ErrorIs(t, err, errCatalogDown)
	assert.Zero(t, store.arrivals)
}

type noopChecker struct{}

func (noopChecker) Check(context.Context, *models.Blueprint, []byte, uint8, map[string]interface{}, *pkgblueprint.Uplink) (*bpdecoder.ReadingCheck, error) {
	return nil, nil
}

type editedBetweenReads struct {
	pinnedAfter *models.DefinitionSnapshot
	arrivals    int
}

func (e *editedBetweenReads) PinnedDefinition(context.Context, models.TransmissionKey) (*models.DefinitionSnapshot, error) {
	return nil, nil
}

func (e *editedBetweenReads) Arrive(_ context.Context, _ *models.UplinkCopy, _ *models.DefinitionSnapshot) (*models.ArrivalResult, error) {
	e.arrivals++
	if e.arrivals == 1 {
		return &models.ArrivalResult{Kind: models.ArrivalRecheck, Pinned: e.pinnedAfter}, nil
	}
	return &models.ArrivalResult{Kind: models.ArrivalJoined, ReadingID: uuid.New()}, nil
}

type definitionsOfVersion struct{ typeEUI byte }

func (d definitionsOfVersion) ResolveForReading(context.Context, int64, *models.EndPoint) (*models.Blueprint, error) {
	return &models.Blueprint{TypeEUI: []byte{d.typeEUI}}, nil
}

func (definitionsOfVersion) GetEndpointCalibration(context.Context, int64, *models.EndPoint) map[string]interface{} {
	return nil
}

type recordingChecker struct{ seen []byte }

func (r *recordingChecker) Check(_ context.Context, bp *models.Blueprint, _ []byte, _ uint8, _ map[string]interface{}, _ *pkgblueprint.Uplink) (*bpdecoder.ReadingCheck, error) {
	r.seen = append(r.seen, bp.TypeEUI[0])
	return &bpdecoder.ReadingCheck{Status: models.CheckUnsigned}, nil
}

func TestReadingCollector_ACopyCheckedWithAnEditedDefinitionIsCheckedOnceMoreWithThePinnedOne(t *testing.T) {
	pinnedBlueprint, err := json.Marshal(&models.Blueprint{TypeEUI: []byte{1}})
	require.NoError(t, err)
	store := &editedBetweenReads{pinnedAfter: &models.DefinitionSnapshot{Blueprint: pinnedBlueprint}}
	checker := &recordingChecker{}
	collector := NewReadingCollector(store, checker, definitionsOfVersion{typeEUI: 2}, nil, logger.NewNop())

	result, err := collector.Collect(&bssci.UplinkPayload{UserData: []byte{1}}, bssci.UplinkIngestOptions{}, &UplinkOwner{Ctx: testutil.TestContext()}, &models.EndPoint{ID: 1})
	require.NoError(t, err)
	assert.Equal(t, []byte{2, 1}, checker.seen, "the copy is checked with the edited definition, then once more with the pinned one")
	assert.Equal(t, 2, store.arrivals)
	assert.NotEmpty(t, result.MessageID)
}

type calibratedDefinitions struct{ calibration map[string]interface{} }

func (calibratedDefinitions) ResolveForReading(context.Context, int64, *models.EndPoint) (*models.Blueprint, error) {
	return &models.Blueprint{SpecJSON: []byte(`{"version":"1.0","typeEui":"70B3D59CD0000095"}`)}, nil
}

func (d calibratedDefinitions) GetEndpointCalibration(context.Context, int64, *models.EndPoint) map[string]interface{} {
	return d.calibration
}

type calibrationRecorder struct{ seen map[string]interface{} }

func (r *calibrationRecorder) Check(_ context.Context, _ *models.Blueprint, _ []byte, _ uint8, calibration map[string]interface{}, _ *pkgblueprint.Uplink) (*bpdecoder.ReadingCheck, error) {
	r.seen = calibration
	return &bpdecoder.ReadingCheck{}, nil
}

func TestReadingCollector_ALiveReadingIsCheckedWithTheEndpointsCalibration(t *testing.T) {
	calibration := map[string]interface{}{"offset": 2.5}
	checker := &calibrationRecorder{}
	collector := NewReadingCollector(&arrivalCounter{}, checker, calibratedDefinitions{calibration}, nil, logger.NewNop())

	_, err := collector.Collect(&bssci.UplinkPayload{UserData: []byte{1}}, bssci.UplinkIngestOptions{}, &UplinkOwner{Ctx: testutil.TestContext()},
		&models.EndPoint{ID: 1})

	require.NoError(t, err)
	assert.Equal(t, calibration, checker.seen, "the decoder gets the calibration the endpoint holds")
}
