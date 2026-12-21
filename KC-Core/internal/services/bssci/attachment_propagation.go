package bssciservices

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/Kiloiot/kilo-service-center/KC-Core/internal/services/grpcservices"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/bssci"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/logger"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/mioty"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
	"github.com/Kiloiot/kilo-service-center/pkg/clock"
)

// AttachPropagateSender sends an attachment decision to the connected base
// stations.
type AttachPropagateSender interface {
	SendAttachPropagateToAll(p bssci.AttachPropagate) []error
	SendDetachPropagateToAll(endpoint bssci.PropagatedEndpoint) []error
	// PropagationTargetCount counts the stations an endpoint the tenant owns is
	// propagated to, which the operation events report.
	PropagationTargetCount(endpointTenantID int64) int
}

// DecidedEndpointReader reads an endpoint with the attachment decision it
// holds.
type DecidedEndpointReader interface {
	GetByID(ctx context.Context, id int64, tenantID int64) (*models.EndPoint, error)
}

// AttachmentPropagation sends an attach or detach decided in the service
// center to the connected base stations in the background and records the
// operation's start and failure events.
type AttachmentPropagation struct {
	stations    AttachPropagateSender
	endpoints   DecidedEndpointReader
	sessionKeys bssci.NetworkSessionKeySource
	events      SystemEventRecorder
	runner      BackgroundRunner
	clock       clock.Clock
	logger      logger.Logger
}

// NewAttachmentPropagation creates the propagation of attachment decisions.
func NewAttachmentPropagation(
	stations AttachPropagateSender,
	endpoints DecidedEndpointReader,
	sessionKeys bssci.NetworkSessionKeySource,
	events SystemEventRecorder,
	runner BackgroundRunner,
	clk clock.Clock,
	log logger.Logger,
) (*AttachmentPropagation, error) {
	switch {
	case stations == nil:
		return nil, errNilAttachPropagateSender
	case endpoints == nil:
		return nil, errNilAttachmentEndpointReader
	case sessionKeys == nil:
		return nil, errNilAttachmentSessionKeys
	case events == nil:
		return nil, errNilAttachmentEvents
	case runner == nil:
		return nil, errNilBackgroundRunner
	case clk == nil:
		return nil, errNilAttachmentClock
	case log == nil:
		return nil, errNilAttachmentLogger
	}
	return &AttachmentPropagation{stations: stations, endpoints: endpoints, sessionKeys: sessionKeys, events: events, runner: runner, clock: clk, logger: log}, nil
}

// PropagateAttach sends every connected base station the attPrp of the
// attachment decision the endpoint holds once it is read back, in the
// background; a station is sent it only while that decision stands.
func (p *AttachmentPropagation) PropagateAttach(ctx context.Context, tenantID int64, ep *models.EndPoint) *grpcservices.EndpointOperationResult {
	op := p.start(ctx, bssci.OperationIDPrefixAttach, bssci.OperationTypeAttach, tenantID, ep)
	p.runInBackground(ctx, func(ctx context.Context) {
		if err := p.sendAttach(ctx, op); err != nil {
			p.recordFailure(ctx, op, err, bssci.EventTypeAttachPropagateFailed)
		}
	})
	return op.result()
}

// PropagateDetach sends every connected base station the detPrp of the
// detachment decision the endpoint holds once it is read back, in the
// background; an endpoint deleted meanwhile is detached by EUI, and one
// attached again meanwhile is sent nothing.
func (p *AttachmentPropagation) PropagateDetach(ctx context.Context, tenantID int64, ep *models.EndPoint) *grpcservices.EndpointOperationResult {
	op := p.start(ctx, bssci.OperationIDPrefixDetach, bssci.OperationTypeDetach, tenantID, ep)
	p.runInBackground(ctx, func(ctx context.Context) {
		endpoint := bssci.PropagatedEndpoint{EUI: op.epEUI, TenantID: op.tenantID, ID: op.endpointID}
		decided, err := p.endpoints.GetByID(ctx, op.endpointID, op.tenantID)
		switch {
		case err == nil && decided.EpStatus == bssci.EndpointStatusAttached:
			p.logger.InfoContext(ctx, LogDetachPropagationSuperseded, logger.FieldEpEui, op.epEUI)
			return
		case err == nil:
			endpoint = bssci.PropagatedEndpointOf(decided)
		case !errors.Is(err, storage.ErrNotFound):
			p.recordFailure(ctx, op, err, bssci.EventTypeDetachPropagateFailed)
			return
		}
		if errs := p.stations.SendDetachPropagateToAll(endpoint); len(errs) > 0 {
			p.recordFailure(ctx, op, errors.Join(errs...), bssci.EventTypeDetachPropagateFailed)
		}
	})
	return op.result()
}

// runInBackground outlives the request that started it; its cancellation
// must not drop the failure event.
func (p *AttachmentPropagation) runInBackground(ctx context.Context, fn func(context.Context)) {
	p.runner.Go(context.WithoutCancel(ctx), func(ctx context.Context) {
		ctx, cancel := context.WithTimeout(ctx, propagateAsyncTimeout)
		defer cancel()
		fn(ctx)
	})
}

// sendAttach reads the endpoint back with its decision and sends its attPrp.
func (p *AttachmentPropagation) sendAttach(ctx context.Context, op propagationOperation) error {
	ep, err := p.endpoints.GetByID(ctx, op.endpointID, op.tenantID)
	if err != nil {
		return err
	}
	nwkSnKey, err := p.sessionKeys.NetworkSessionKey(ctx, ep)
	if err != nil {
		return err
	}
	if len(nwkSnKey) != endpointKeyLength {
		p.logger.ErrorContext(ctx, LogInvalidNetworkKeyBypassedValidation,
			logger.FieldLength, len(nwkSnKey),
			logger.FieldEpEui, mioty.FormatEUI64(ep.EUI.ToUint64()))
		return fmt.Errorf(errFmtNetworkKeyLength, len(nwkSnKey))
	}
	if errs := p.stations.SendAttachPropagateToAll(bssci.AttachPropagateOf(ep, nwkSnKey)); len(errs) > 0 {
		return errors.Join(errs...)
	}
	return nil
}

// propagationOperation is one propagation as its events describe it.
type propagationOperation struct {
	id         string
	tenantID   int64
	endpointID int64
	epEUI      uint64
	stations   int
}

func (o propagationOperation) result() *grpcservices.EndpointOperationResult {
	return &grpcservices.EndpointOperationResult{OperationID: o.id, Status: bssci.OperationStatusInitiated}
}

func (p *AttachmentPropagation) start(ctx context.Context, idPrefix, operationType string, tenantID int64, ep *models.EndPoint) propagationOperation {
	op := propagationOperation{
		id:         fmt.Sprintf(bssci.OperationIDFormat, idPrefix, ep.ID, p.clock.Now().UnixNano()),
		tenantID:   tenantID,
		endpointID: ep.ID,
		epEUI:      ep.EUI.ToUint64(),
		stations:   p.stations.PropagationTargetCount(ep.TenantID),
	}
	p.recordStart(ctx, op, operationType)
	return op
}

// eventDetails describe the operation to the endpoint's owner; the stations
// of the radio network may serve other tenants, so they are only counted.
func (p *AttachmentPropagation) eventDetails(op propagationOperation) map[string]interface{} {
	return map[string]interface{}{
		bssci.EventKeyOperationID:   op.id,
		bssci.EventKeyEndpointID:    op.endpointID,
		bssci.EventKeyEpEui:         mioty.FormatEUI64(op.epEUI),
		bssci.EventKeyTargetBS:      describeTargetBaseStations(op.stations),
		bssci.EventKeyTargetBSCount: op.stations,
	}
}

// recordFailure logs the cause and records the failure for the endpoint's
// owner by its catalog reason only: the cause names sessions and base
// stations that may serve other tenants.
func (p *AttachmentPropagation) recordFailure(ctx context.Context, op propagationOperation, cause error, eventType string) {
	p.logger.WarnContext(ctx, LogAttachmentPropagationFailed,
		logger.FieldOperationIDSnake, op.id,
		logger.FieldEpEui, mioty.FormatEUI64(op.epEUI),
		logger.FieldError, cause)
	reason := bssci.ResolveErrorMessage(bssci.ErrPropagationBroadcastFailure)
	details := p.eventDetails(op)
	details[bssci.EventKeyError] = reason
	if err := p.storeEvent(ctx, op, eventType, models.EventSeverityError, bssci.TitleOperationFailed,
		fmt.Sprintf(bssci.DescriptionOperationFailedFormat, describeTargetBaseStations(op.stations), reason), details); err != nil {
		p.logger.ErrorContext(ctx, LogFailedToLogFailureEvent, logger.FieldError, err)
	}
}

func (p *AttachmentPropagation) recordStart(ctx context.Context, op propagationOperation, operationType string) {
	details := p.eventDetails(op)
	details[bssci.EventKeyOperationType] = operationType
	eventType, title, description := bssci.EventTypeAttachPropagateInitiated, bssci.TitleAttachPropagateInitiated, bssci.DescriptionAttachPropagateEndpoint
	if operationType == bssci.OperationTypeDetach {
		eventType, title, description = bssci.EventTypeDetachPropagateInitiated, bssci.TitleDetachPropagateInitiated, bssci.DescriptionDetachPropagateEndpoint
	}
	if err := p.storeEvent(ctx, op, eventType, models.EventSeverityInfo, title, description, details); err != nil {
		p.logger.WarnContext(ctx, LogFailedToLogStartEvent, logger.FieldError, err)
	}
}

// storeEvent records one propagation event for the endpoint's tenant.
func (p *AttachmentPropagation) storeEvent(ctx context.Context, op propagationOperation, eventType, severity, title, description string, details map[string]interface{}) error {
	detailsJSON, err := json.Marshal(details)
	if err != nil {
		return fmt.Errorf(errFmtEncodeEventDetails, err)
	}
	now := p.clock.Now()
	endpointID := op.endpointID
	return p.events.CreateEvent(ctx, &models.SystemEvent{
		TenantID:    fmt.Sprintf("%d", op.tenantID),
		EventType:   eventType,
		Category:    bssci.EventCategoryEndpoint,
		Severity:    severity,
		Title:       title,
		Description: description,
		Details:     detailsJSON,
		Status:      bssci.EventStatusNew,
		SourceType:  bssci.EventSourceTypeEndpoint,
		SourceName:  mioty.FormatEUI64(op.epEUI),
		EndpointID:  &endpointID,
		CreatedAt:   now,
		UpdatedAt:   now,
	})
}

// describeTargetBaseStations describes how many base stations an operation targets.
func describeTargetBaseStations(count int) string {
	if count == 0 {
		return descNoBaseStations
	}
	return fmt.Sprintf(descFmtBaseStationCount, count)
}
