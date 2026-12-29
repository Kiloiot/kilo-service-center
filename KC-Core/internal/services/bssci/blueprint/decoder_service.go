// Package blueprint provides the MIOTY Application Layer payload decoder service.
// This package is internal to KC-Core and implements the BlueprintDecoder interface
// defined in pkg/bssci/contracts.go per Dependency Inversion principle.
package blueprint

import (
	"context"
	"errors"
	"fmt"
	"maps"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/blueprint"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/logger"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

// DecoderService implements the BlueprintDecoder interface for payload decoding.
// It decodes payloads according to the MIOTY Application Layer Specification
// 1.1.0, section 2.2, after opening them per section 3.
type DecoderService struct {
	log     logger.Logger
	openers map[blueprint.CryptoMode]payloadOpener
}

// componentBlueprintDecoder labels this component in structured logs.
const componentBlueprintDecoder = "blueprint-decoder"

// NewDecoderService creates a decoder that opens protected payloads with layer.
func NewDecoderService(log logger.Logger, layer ApplicationLayer) (*DecoderService, error) {
	if layer.Keys == nil || layer.Counters == nil || layer.Heard == nil {
		return nil, errNilApplicationLayer
	}
	return &DecoderService{
		log:     log.WithField(logger.FieldComponent, componentBlueprintDecoder),
		openers: newPayloadOpeners(layer),
	}, nil
}

// Decode decodes raw payload using blueprint spec for given format ID; uplink
// names the telegram it arrived in, nil for a preview. Implements the
// BlueprintDecoder interface: a payload that cannot be decoded is a failed
// result, and only unavailable application layer state is an error.
func (s *DecoderService) Decode(
	ctx context.Context,
	bp *models.Blueprint,
	userData []byte,
	formatID uint8,
	calibration map[string]interface{},
	uplink *blueprint.Uplink,
) (*blueprint.DecodeResult, error) {
	spec, err := blueprint.ParseAndValidate(bp.SpecJSON)
	if err != nil {
		return s.refuseBlueprint(ctx, bp, err), nil
	}
	format := spec.GetUplinkFormat(formatID)
	if format == nil {
		s.log.DebugContext(ctx, LogBlueprintFormatIDNotFound,
			logger.FieldBlueprintID, bp.ID,
			logger.FieldFormatID, formatID)
		return blueprint.NewDecodeError(
			blueprint.ErrFormatIDNotFound,
			fmt.Sprintf(errFmtFormatIDNotInBlueprint, formatID, blueprint.FormatName(formatID)),
		), nil
	}
	decoded, err := s.decodeFormat(ctx, format, uplink, userData, mergeCalibration(spec.Calibration, calibration))
	if errors.Is(err, errApplicationLayerUnavailable) {
		return nil, err
	}
	if err != nil {
		s.log.DebugContext(ctx, LogBlueprintPayloadDecodeFailed,
			logger.FieldBlueprintID, bp.ID,
			logger.FieldFormatID, formatID,
			logger.FieldActualBytes, len(userData),
			logger.FieldError, err)
		return failedResult(err), nil
	}
	s.log.DebugContext(ctx, LogBlueprintPayloadDecoded,
		logger.FieldBlueprintID, bp.ID,
		logger.FieldFormatID, formatID,
		logger.FieldFieldCountSnake, len(decoded))
	return blueprint.NewDecodeResult(decoded, formatID, bp.Version), nil
}

// decodeFormat reads no payload bit before the payload is opened with its cryptography mode.
func (s *DecoderService) decodeFormat(
	ctx context.Context, format *blueprint.PayloadFormat, uplink *blueprint.Uplink, userData []byte, calibration map[string]interface{},
) (map[string]interface{}, error) {
	mode, err := format.CryptoMode()
	if err != nil {
		return nil, err
	}
	if probe := probeOf(ctx); probe != nil {
		probe.setAuthenticated(mode.Describe().Authenticated)
	}
	opener, ok := s.openers[mode]
	if !ok {
		return nil, fmt.Errorf(errFmtNoPayloadOpener, uint8(mode))
	}
	program, err := compileFormat(format)
	if err != nil {
		return nil, err
	}
	applicationData, err := opener.open(ctx, uplink, userData)
	if err != nil {
		return nil, err
	}
	return program.decodePayload(applicationData, calibration)
}

func (s *DecoderService) refuseBlueprint(ctx context.Context, bp *models.Blueprint, err error) *blueprint.DecodeResult {
	var invalid *blueprint.ValidationError
	if errors.As(err, &invalid) {
		s.log.WarnContext(ctx, LogBlueprintValidationFailed,
			logger.FieldBlueprintID, bp.ID,
			logger.FieldError, err)
		return blueprint.NewDecodeError(invalid.Token, invalid.Detail)
	}
	s.log.WarnContext(ctx, LogBlueprintSpecParseFailed,
		logger.FieldBlueprintID, bp.ID,
		logger.FieldError, err)
	var malformed *blueprint.ParseError
	if errors.As(err, &malformed) {
		return blueprint.NewDecodeError(malformed.Token, malformed.Detail)
	}
	return blueprint.NewDecodeError(blueprint.ErrInvalidBlueprintJSON, err.Error())
}

func failedResult(err error) *blueprint.DecodeResult {
	var invalid *blueprint.ValidationError
	if errors.As(err, &invalid) {
		return blueprint.NewDecodeError(invalid.Token, invalid.Detail)
	}
	var failed *blueprint.DecodeError
	if !errors.As(err, &failed) {
		return blueprint.NewDecodeError(blueprint.ErrInternalDecodePanic, err.Error())
	}
	if failed.Component == "" {
		return blueprint.NewDecodeError(failed.Token, failed.Detail)
	}
	return blueprint.NewDecodeError(failed.Token, fmt.Sprintf(errFmtComponentDetail, failed.Component, failed.Detail))
}

// mergeCalibration merges blueprint-level calibration defaults with per-device overrides.
// Device-level values take precedence over blueprint defaults.
func mergeCalibration(defaults, device map[string]interface{}) map[string]interface{} {
	merged := make(map[string]interface{}, len(defaults)+len(device))
	maps.Copy(merged, defaults)
	maps.Copy(merged, device)
	return merged
}
