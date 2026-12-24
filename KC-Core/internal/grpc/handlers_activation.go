package grpc

import (
	"context"
	"errors"
	"fmt"
	"strconv"

	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	pb "github.com/Kiloiot/kilo-service-center/KC-Core/api/gen/kilocenter/v1"
	"github.com/Kiloiot/kilo-service-center/KC-Core/internal/services/activation"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/audit"
	grpcerrors "github.com/Kiloiot/kilo-service-center/KC-Core/pkg/grpc"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/logger"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
	pkgcontext "github.com/Kiloiot/kilo-service-center/pkg/context"
)

// EndpointActivator moves one endpoint at a time to the new rules.
type EndpointActivator interface {
	Assess(ctx context.Context, tenantID int64, eui models.EUI) (*activation.Status, error)
	StartDraining(ctx context.Context, tenantID int64, eui models.EUI, request activation.Request) (*activation.Status, error)
	CancelDraining(ctx context.Context, tenantID int64, eui models.EUI) (*activation.Status, error)
	Activate(ctx context.Context, tenantID int64, eui models.EUI) (*activation.Status, error)
}

// ActivationHandlers serves the switch of endpoints to the new rules.
type ActivationHandlers struct {
	activator EndpointActivator
	audit     AuditRecorder
	log       logger.Logger
}

// NewActivationHandlers builds the group; the activator is required.
func NewActivationHandlers(activator EndpointActivator, recorder AuditRecorder, log logger.Logger) (*ActivationHandlers, error) {
	if activator == nil {
		return nil, errors.New(errMsgActivatorCannotBeNil)
	}
	return &ActivationHandlers{activator: activator, audit: recorder, log: log}, nil
}

// activationTarget is the endpoint a request names, which every request of the group does alike.
type activationTarget interface {
	GetEpEui() string
	GetTenantId() string
}

// activationEvent is how a finished step is recorded.
type activationEvent struct{ eventType, title, description string }

var (
	activationApproved = activationEvent{models.EventTypeEndpointActivationApproved,
		models.EventTitleEndpointActivationApproved, models.EventDescriptionEndpointActivationApproved}
	activationWithdrawn = activationEvent{models.EventTypeEndpointActivationWithdrawn,
		models.EventTitleEndpointActivationWithdrawn, models.EventDescriptionEndpointActivationWithdrawn}
	activationDone = activationEvent{models.EventTypeEndpointActivated,
		models.EventTitleEndpointActivated, models.EventDescriptionEndpointActivated}
)

// AssessEndpointActivation reports what the switch would mean for an endpoint; it changes nothing.
func (h *ActivationHandlers) AssessEndpointActivation(
	ctx context.Context, req *pb.AssessEndpointActivationRequest,
) (*pb.EndpointActivation, error) {
	return h.step(ctx, req, nil, h.activator.Assess)
}

// StartEndpointDraining records the caller's approval and holds the endpoint's downlinks.
func (h *ActivationHandlers) StartEndpointDraining(
	ctx context.Context, req *pb.StartEndpointDrainingRequest,
) (*pb.EndpointActivation, error) {
	approver, err := pkgcontext.GetUserID(ctx)
	if err != nil {
		return nil, activationError(grpcerrors.ErrTokenAdminRequired)
	}
	request := activation.Request{
		SetupNumber: req.GetSetupNumber(), SessionNumber: req.GetSessionNumber(), ApprovedBy: approver,
		UnprotectedPolicy: unprotectedPolicyModel(req.GetUnprotectedPolicy()),
	}
	if corrected := req.GetCorrectedPreAttach(); corrected != nil {
		value := corrected.GetValue()
		request.CorrectedPreAttach = &value
	}
	return h.step(ctx, req, &activationApproved, func(ctx context.Context, tenantID int64, eui models.EUI) (*activation.Status, error) {
		return h.activator.StartDraining(ctx, tenantID, eui, request)
	})
}

// CancelEndpointDraining returns an endpoint to the previous rules before its switch.
func (h *ActivationHandlers) CancelEndpointDraining(
	ctx context.Context, req *pb.CancelEndpointDrainingRequest,
) (*pb.EndpointActivation, error) {
	return h.step(ctx, req, &activationWithdrawn, h.activator.CancelDraining)
}

// ActivateEndpoint switches a drained endpoint; an answer that is still draining names the open work.
func (h *ActivationHandlers) ActivateEndpoint(
	ctx context.Context, req *pb.ActivateEndpointRequest,
) (*pb.EndpointActivation, error) {
	return h.step(ctx, req, &activationDone, h.activator.Activate)
}

func (h *ActivationHandlers) step(
	ctx context.Context, target activationTarget, event *activationEvent,
	run func(context.Context, int64, models.EUI) (*activation.Status, error),
) (*pb.EndpointActivation, error) {
	tenantID, err := GetTenantFromContext(ctx)
	if err != nil {
		return nil, err
	}
	if target.GetTenantId() != "" && target.GetTenantId() != strconv.FormatInt(tenantID, 10) {
		return nil, activationError(grpcerrors.ErrTokenTenantAccessDenied)
	}
	eui := models.EUIFromString(target.GetEpEui())
	if eui == (models.EUI{}) {
		return nil, activationError(grpcerrors.ErrTokenInvalidEndpointEUIFormat)
	}
	reached, err := run(ctx, tenantID, eui)
	if err != nil {
		return nil, h.mapActivationError(ctx, err)
	}
	if event != nil && (event != &activationDone || reached.Endpoint.RulesStatus == models.RulesActive) {
		h.record(ctx, tenantID, reached.Endpoint, *event)
	}
	return activationToProto(tenantID, reached), nil
}

func (h *ActivationHandlers) record(ctx context.Context, tenantID int64, endpoint *models.EndPoint, event activationEvent) {
	epEui := endpoint.EUI.String()
	h.audit.Record(ctx, audit.Event{
		TenantID:    tenantID,
		Category:    models.EventCategoryAudit,
		EventType:   event.eventType,
		Title:       event.title,
		Description: fmt.Sprintf(event.description, epEui),
		SourceType:  models.SourceTypeEndpoint,
		SourceName:  epEui,
		EndpointID:  &endpoint.ID,
		Details: map[string]any{
			models.EventDetailKeyEpEui:         epEui,
			models.EventDetailKeySetupNumber:   endpoint.SetupNumber,
			models.EventDetailKeySessionNumber: endpoint.SessionNumber,
		},
	})
}

// activationErrorTokens maps each refusal onto its answer.
var activationErrorTokens = []struct {
	err   error
	token string
}{
	{storage.ErrNotFound, grpcerrors.ErrTokenEndpointNotFound},
	{storage.ErrEndpointActive, grpcerrors.ErrTokenEndpointActive},
	{storage.ErrEndpointNotDraining, grpcerrors.ErrTokenEndpointNotDraining},
	{storage.ErrActivationStale, grpcerrors.ErrTokenActivationStale},
	{activation.ErrBlocked, grpcerrors.ErrTokenActivationBlocked},
}

func (h *ActivationHandlers) mapActivationError(ctx context.Context, err error) error {
	for _, known := range activationErrorTokens {
		if errors.Is(err, known.err) {
			return activationError(known.token)
		}
	}
	h.log.ErrorContext(ctx, LogEndpointActivationFailed, logger.FieldError, err)
	return activationError(grpcerrors.ErrTokenActivationFailed)
}

func activationError(token string) error {
	return status.Error(grpcerrors.GetGRPCCode(token), grpcerrors.ResolveErrorMessage(token))
}

var unprotectedPolicyProto = map[models.UnprotectedPolicy]pb.UnprotectedPolicy{
	models.UnprotectedDeliver:  pb.UnprotectedPolicy_UNPROTECTED_POLICY_DELIVER,
	models.UnprotectedWithhold: pb.UnprotectedPolicy_UNPROTECTED_POLICY_WITHHOLD,
}

func unprotectedPolicyModel(policy pb.UnprotectedPolicy) *models.UnprotectedPolicy {
	for stored, shown := range unprotectedPolicyProto {
		if shown == policy {
			return &stored
		}
	}
	return nil
}

func activationToProto(tenantID int64, reached *activation.Status) *pb.EndpointActivation {
	result := &pb.EndpointActivation{
		EpEui:         reached.Endpoint.EUI.String(),
		TenantId:      strconv.FormatInt(tenantID, 10),
		RulesState:    rulesStateProto[reached.Endpoint.RulesStatus],
		SetupNumber:   reached.Endpoint.SetupNumber,
		SessionNumber: reached.Endpoint.SessionNumber,
	}
	for _, finding := range reached.Findings {
		shown := &pb.ActivationFinding{Code: finding.Code, Message: finding.Message, Blocking: finding.Blocking}
		for _, station := range finding.BaseStations {
			shown.BaseStations = append(shown.BaseStations, station.String())
		}
		result.Findings = append(result.Findings, shown)
	}
	if approval := reached.Approval; approval != nil {
		result.ApprovedBy, result.ApprovedAt = approval.ApprovedBy, timestamppb.New(approval.ApprovedAt)
		if approval.ActivatedAt != nil {
			result.ActivatedAt = timestamppb.New(*approval.ActivatedAt)
		}
		if approval.UnprotectedPolicy != nil {
			result.UnprotectedPolicy = unprotectedPolicyProto[*approval.UnprotectedPolicy]
		}
	}
	return result
}
