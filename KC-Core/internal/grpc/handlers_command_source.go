package grpc

import (
	"context"
	"errors"
	"fmt"
	"strconv"

	"google.golang.org/grpc/status"

	pb "github.com/Kiloiot/kilo-service-center/KC-Core/api/gen/kilocenter/v1"
	"github.com/Kiloiot/kilo-service-center/KC-Core/internal/services/commandsource"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/audit"
	grpcerrors "github.com/Kiloiot/kilo-service-center/KC-Core/pkg/grpc"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/logger"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/mioty"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

// CommandSourceDecider decides who protects the commands of an endpoint's key.
type CommandSourceDecider interface {
	Set(ctx context.Context, tenantID int64, eui models.EUI, request commandsource.Request) (*models.CommandSource, error)
}

// CommandSourceHandlers serves the decision of who protects an endpoint's commands.
type CommandSourceHandlers struct {
	decider CommandSourceDecider
	audit   AuditRecorder
	log     logger.Logger
}

// NewCommandSourceHandlers builds the group; the decider is required.
func NewCommandSourceHandlers(decider CommandSourceDecider, recorder AuditRecorder, log logger.Logger) (*CommandSourceHandlers, error) {
	if decider == nil {
		return nil, errors.New(errMsgCommandSourceDeciderCannotBeNil)
	}
	return &CommandSourceHandlers{decider: decider, audit: recorder, log: log}, nil
}

var commandSourceProto = map[models.SourceType]pb.CommandSourceType{
	models.SourceKiloCenter:        pb.CommandSourceType_COMMAND_SOURCE_TYPE_KILOCENTER,
	models.SourceApplicationCenter: pb.CommandSourceType_COMMAND_SOURCE_TYPE_APPLICATION_CENTER,
}

// commandSourceErrorTokens maps each refusal onto its answer.
var commandSourceErrorTokens = []struct {
	err   error
	token string
}{
	{storage.ErrNotFound, grpcerrors.ErrTokenEndpointNotFound},
	{commandsource.ErrInvalidSource, grpcerrors.ErrTokenCommandSourceInvalid},
	{storage.ErrNoKeyFingerprint, grpcerrors.ErrTokenCommandSourceNeedsKey},
	{storage.ErrCounterBelowLast, grpcerrors.ErrTokenCounterBelowLast},
}

// SetCommandSource decides who protects the commands of the endpoint's present application key, in the
// endpoint's own company.
func (h *CommandSourceHandlers) SetCommandSource(ctx context.Context, req *pb.SetCommandSourceRequest) (*pb.CommandSource, error) {
	tenantID, err := GetTenantFromContext(ctx)
	if err != nil {
		return nil, err
	}
	if req.GetTenantId() != "" && req.GetTenantId() != strconv.FormatInt(tenantID, 10) {
		return nil, commandSourceError(grpcerrors.ErrTokenTenantAccessDenied)
	}
	eui := models.EUIFromString(req.GetEpEui())
	if eui == (models.EUI{}) {
		return nil, commandSourceError(grpcerrors.ErrTokenInvalidEndpointEUIFormat)
	}
	request := commandsource.Request{Type: commandSourceModel(req.GetSource()), LastUsedNumber: lastUsedNumber(req)}
	if req.GetAcEui() != "" {
		center := models.EUIFromString(req.GetAcEui())
		if center == (models.EUI{}) {
			return nil, commandSourceError(grpcerrors.ErrTokenCommandSourceInvalid)
		}
		request.ACEUI = center.ToUint64()
	}
	decided, err := h.decider.Set(ctx, tenantID, eui, request)
	if err != nil {
		return nil, h.mapCommandSourceError(ctx, err)
	}
	h.record(ctx, tenantID, eui, decided, request.LastUsedNumber)
	return commandSourceToProto(tenantID, eui, decided), nil
}

func (h *CommandSourceHandlers) record(ctx context.Context, tenantID int64, eui models.EUI, decided *models.CommandSource, lastUsed *uint32) {
	epEui := eui.String()
	details := map[string]any{models.EventDetailKeyEpEui: epEui, models.EventDetailKeyCommandSource: string(decided.Type)}
	if len(decided.ACEUI) > 0 {
		details[models.EventDetailKeyAcEui] = mioty.FormatEUIBytes(decided.ACEUI)
	}
	if lastUsed != nil {
		details[models.EventDetailKeyLastUsedNumber] = *lastUsed
	}
	h.audit.Record(ctx, audit.Event{
		TenantID:    tenantID,
		Category:    models.EventCategoryAudit,
		EventType:   models.EventTypeEndpointCommandSourceSet,
		Title:       models.EventTitleEndpointCommandSourceSet,
		Description: fmt.Sprintf(models.EventDescriptionEndpointCommandSourceSet, epEui, decided.Type),
		SourceType:  models.SourceTypeEndpoint,
		SourceName:  epEui,
		EndpointID:  &decided.EndpointID,
		Details:     details,
	})
}

func (h *CommandSourceHandlers) mapCommandSourceError(ctx context.Context, err error) error {
	for _, known := range commandSourceErrorTokens {
		if errors.Is(err, known.err) {
			return commandSourceError(known.token)
		}
	}
	h.log.ErrorContext(ctx, LogCommandSourceDecisionFailed, logger.FieldError, err)
	return commandSourceError(grpcerrors.ErrTokenInternalError)
}

func commandSourceError(token string) error {
	return status.Error(grpcerrors.GetGRPCCode(token), grpcerrors.ResolveErrorMessage(token))
}

func commandSourceModel(source pb.CommandSourceType) models.SourceType {
	for stored, shown := range commandSourceProto {
		if shown == source {
			return stored
		}
	}
	return ""
}

func lastUsedNumber(req *pb.SetCommandSourceRequest) *uint32 {
	if req.GetLastUsedNumber() == nil {
		return nil
	}
	value := req.GetLastUsedNumber().GetValue()
	return &value
}

func commandSourceToProto(tenantID int64, eui models.EUI, decided *models.CommandSource) *pb.CommandSource {
	result := &pb.CommandSource{
		EpEui:    eui.String(),
		TenantId: strconv.FormatInt(tenantID, 10),
		Source:   commandSourceProto[decided.Type],
		Revision: decided.Revision,
	}
	if len(decided.ACEUI) > 0 {
		result.AcEui = mioty.FormatEUIBytes(decided.ACEUI)
	}
	return result
}
