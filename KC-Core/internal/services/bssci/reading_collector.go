package bssciservices

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/google/uuid"

	bpdecoder "github.com/Kiloiot/kilo-service-center/KC-Core/internal/services/bssci/blueprint"
	pkgblueprint "github.com/Kiloiot/kilo-service-center/KC-Core/pkg/blueprint"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/bssci"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/logger"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/mioty"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

// ReadingStore keeps the copies of a transmission until it is decided.
type ReadingStore interface {
	Arrive(ctx context.Context, received *models.UplinkCopy, snapshot *models.DefinitionSnapshot) (*models.ArrivalResult, error)
	PinnedDefinition(ctx context.Context, key models.TransmissionKey) (*models.DefinitionSnapshot, error)
}

// ReadingDefinitions finds the definition an endpoint's readings are decoded with; a failed read is an error.
type ReadingDefinitions interface {
	ResolveForReading(ctx context.Context, tenantID int64, endpoint *models.EndPoint) (*models.Blueprint, error)
	GetEndpointCalibration(ctx context.Context, tenantID int64, endpoint *models.EndPoint) map[string]interface{}
}

// ReadingChecker opens and decodes a copy once without using any counter.
type ReadingChecker interface {
	Check(ctx context.Context, bp *models.Blueprint, userData []byte, formatID uint8,
		calibration map[string]interface{}, uplink *pkgblueprint.Uplink) (*bpdecoder.ReadingCheck, error)
}

// ReadingCollector stores each copy of a transmission, after its one check,
// and tells the station once the copy is kept; the reading is made later.
type ReadingCollector struct {
	store        ReadingStore
	checker      ReadingChecker
	definitions  ReadingDefinitions
	joins        ReservedJoins
	joinChecker  ReadingChecker
	dlrxStatuses DLRXStatusReader
	logger       logger.Logger
}

// NewReadingCollector creates the collector; checker and definitions may be nil when no definitions exist.
func NewReadingCollector(store ReadingStore, checker ReadingChecker, definitions ReadingDefinitions, dlrx DLRXStatusReader, log logger.Logger) *ReadingCollector {
	return &ReadingCollector{store: store, checker: checker, definitions: definitions, dlrxStatuses: dlrx, logger: log}
}

// Collect stores the copy of an uplink whose owner and endpoint are known.
func (c *ReadingCollector) Collect(payload *bssci.UplinkPayload, opts bssci.UplinkIngestOptions, owner *UplinkOwner, endpoint *models.EndPoint) (*bssci.IngestResult, error) {
	ctx := owner.Ctx
	key := models.TransmissionKey{
		TenantID: owner.TenantID, EndpointID: endpoint.ID, SetupNumber: endpoint.SetupNumber,
		SessionNumber: endpoint.SessionNumber, PacketCnt: payload.PacketCnt,
	}
	msg := receptionMessage(payload, owner)
	hydrateDLRX(ctx, c.dlrxStatuses, c.logger, msg)
	received := &models.UplinkCopy{
		Key: key, Message: msg, StationSessionID: opts.StationSessionID, IsOwnStation: opts.StationSessionID > 0 && opts.ServingTenantID == owner.TenantID,
		Check: models.CheckUnsigned,
	}
	if owner.OrgUUID != uuid.Nil {
		received.OrgUUID = &owner.OrgUUID
	}
	snapshot, err := c.checkCopy(ctx, payload, endpoint, key, received)
	if err != nil {
		return nil, err
	}
	arrived, err := c.store.Arrive(ctx, received, snapshot)
	if err == nil && arrived.Kind == models.ArrivalRecheck {
		arrived, err = c.recheckAndArrive(ctx, payload, endpoint, key, received, arrived.Pinned)
	}
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errPersistUplinkFailed, err)
	}
	return &bssci.IngestResult{
		IsDuplicate: arrived.Kind != models.ArrivalNew && arrived.Kind != models.ArrivalRepeat, IsPending: true,
		OwnerTenantID: owner.TenantID, OwnerOrgUUID: owner.OrgUUID, MessageID: arrived.ReadingID.String(),
	}, nil
}

func receptionMessage(payload *bssci.UplinkPayload, owner *UplinkOwner) *mioty.ULDataMessage {
	msg := &mioty.ULDataMessage{
		CommandType: mioty.CmdULData, OpId: payload.OpID, EpEui: payload.EpEUI, BsEui: payload.BsEUI, TenantID: owner.TenantID,
		RxTime: payload.RxTime, PacketCnt: payload.PacketCnt, SNR: payload.SNR, RSSI: payload.RSSI, UserData: payload.UserData,
		DlOpen: payload.DLOpen, ResponseExp: payload.ResponseExp, DlAck: payload.DlAck, EqSnr: payload.EqSNR,
		RxDuration: payload.RxDuration, Profile: payload.Profile, Mode: payload.Mode, Format: payload.Format, Subpackets: payload.Subpackets,
		BaseStations: []mioty.BaseStationReception{{
			BsEui: payload.BsEUI, RxTime: payload.RxTime, RxDuration: payload.RxDuration, Snr: payload.SNR, Rssi: payload.RSSI,
			EqSnr: payload.EqSNR, Profile: payload.Profile, Mode: payload.Mode, Subpackets: payload.Subpackets,
		}},
	}
	if owner.OrgUUID != uuid.Nil {
		org := owner.OrgUUID.String()
		msg.OrgUUID = &org
	}
	return msg
}

// checkCopy decodes the copy with the definition its transmission is pinned to and records what the check found on the received one.
func (c *ReadingCollector) checkCopy(ctx context.Context, payload *bssci.UplinkPayload, endpoint *models.EndPoint,
	key models.TransmissionKey, received *models.UplinkCopy,
) (*models.DefinitionSnapshot, error) {
	received.Message.DecodeStatus = pkgblueprint.DecodeStatusSkipped
	if c.definitions == nil || c.checker == nil || len(payload.UserData) == 0 {
		return nil, nil
	}
	snapshot, err := c.store.PinnedDefinition(ctx, key)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errPersistUplinkFailed, err)
	}
	return c.checkUnder(ctx, payload, endpoint, key, received, snapshot)
}

// checkUnder checks the copy with the definition pinned, else the one in force now.
func (c *ReadingCollector) checkUnder(ctx context.Context, payload *bssci.UplinkPayload, endpoint *models.EndPoint,
	key models.TransmissionKey, received *models.UplinkCopy, snapshot *models.DefinitionSnapshot,
) (*models.DefinitionSnapshot, error) {
	definition, calibration, err := c.definitionFor(ctx, snapshot, endpoint, key.TenantID)
	if err != nil || definition == nil {
		return snapshot, err
	}
	if snapshot == nil {
		if snapshot, err = newSnapshot(definition, calibration); err != nil {
			return nil, err
		}
	}
	msg := received.Message
	msg.DecodeStatus, msg.BlueprintTypeEUI = pkgblueprint.DecodeStatusPending, definition.TypeEUI
	if definition.ID != uuid.Nil {
		msg.BlueprintVersionID = &definition.ID
	}
	run := checkRun{definition: definition, calibration: calibration, payload: payload, key: key}
	checked, err := run.check(ctx, c.checker)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errPersistUplinkFailed, err)
	}
	c.apply(msg, received, checked)
	if err := c.proveJoin(ctx, run, endpoint, received); err != nil {
		return nil, fmt.Errorf("%w: %w", errPersistUplinkFailed, err)
	}
	return snapshot, nil
}

// apply puts what the one check of a copy found on the copy.
func (c *ReadingCollector) apply(msg *mioty.ULDataMessage, received *models.UplinkCopy, checked *bpdecoder.ReadingCheck) {
	received.Check, received.ApplicationCounter, received.ApplicationKeyCheck = checked.Status, checked.ApplicationCounter, checked.ApplicationKeyCheck
	c.recordDecode(msg, received, checked.Decode)
}

// definitionFor is the definition pinned to the transmission, else the one in force now.
func (c *ReadingCollector) definitionFor(ctx context.Context, pinned *models.DefinitionSnapshot, endpoint *models.EndPoint, tenantID int64) (*models.Blueprint, map[string]interface{}, error) {
	if pinned != nil {
		return pinnedDefinition(pinned)
	}
	definition, err := c.definitions.ResolveForReading(ctx, tenantID, endpoint)
	if err != nil {
		c.logger.WarnContext(ctx, bssci.LogBSSCIBlueprintResolutionFailed, logger.FieldEpEuiSnake, endpoint.EUI, logger.FieldError, err)
		return nil, nil, fmt.Errorf("%w: %w", errPersistUplinkFailed, err)
	}
	if definition == nil {
		return nil, nil, nil
	}
	return definition, c.definitions.GetEndpointCalibration(ctx, tenantID, endpoint), nil
}

func newSnapshot(definition *models.Blueprint, calibration map[string]interface{}) (*models.DefinitionSnapshot, error) {
	spec, err := json.Marshal(definition)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errPersistUplinkFailed, err)
	}
	values, err := json.Marshal(calibration)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errPersistUplinkFailed, err)
	}
	return &models.DefinitionSnapshot{Blueprint: spec, Calibration: values}, nil
}

func pinnedDefinition(snapshot *models.DefinitionSnapshot) (*models.Blueprint, map[string]interface{}, error) {
	if len(snapshot.Blueprint) == 0 {
		return nil, nil, nil
	}
	var definition models.Blueprint
	if err := json.Unmarshal(snapshot.Blueprint, &definition); err != nil {
		return nil, nil, fmt.Errorf("%w: %w", errPersistUplinkFailed, err)
	}
	var calibration map[string]interface{}
	if len(snapshot.Calibration) > 0 {
		if err := json.Unmarshal(snapshot.Calibration, &calibration); err != nil {
			return nil, nil, fmt.Errorf("%w: %w", errPersistUplinkFailed, err)
		}
	}
	return &definition, calibration, nil
}

// recordDecode puts the outcome of the decoding on the copy: the readable values and, when text holds a zero character, its exact form.
func (c *ReadingCollector) recordDecode(msg *mioty.ULDataMessage, received *models.UplinkCopy, result *pkgblueprint.DecodeResult) {
	if result == nil {
		return
	}
	if !result.Success {
		msg.DecodeStatus, msg.DecodeErrorCode = pkgblueprint.DecodeStatusFailed, result.ErrorCode
		return
	}
	raw, err := json.Marshal(result.DecodedData)
	if err == nil {
		var text models.DecodedText
		if text, err = models.SplitDecodedText(raw); err == nil {
			msg.DecodedPayload, received.DecodedExact, msg.DecodeStatus = text.Readable, text.Exact, pkgblueprint.DecodeStatusSuccess
			return
		}
	}
	msg.DecodeStatus, msg.DecodeErrorCode = pkgblueprint.DecodeStatusFailed, pkgblueprint.ErrInternalParseError
}
