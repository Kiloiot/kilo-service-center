package grpc

import (
	"context"
	"errors"
	"fmt"

	"google.golang.org/grpc/status"

	pb "github.com/Kiloiot/kilo-service-center/KC-Core/api/gen/kilocenter/v1"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/audit"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/bssci"
	grpcerrors "github.com/Kiloiot/kilo-service-center/KC-Core/pkg/grpc"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/logger"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

// SetBaseStationNetworkApproval approves a base station of any tenant for the
// shared network, or withdraws the approval; the authorization policy admits
// system administrators only. A change is recorded under the station's tenant.
func (s *BaseStationHandlers) SetBaseStationNetworkApproval(ctx context.Context,
	req *pb.SetBaseStationNetworkApprovalRequest) (*pb.BaseStation, error) {
	if req.GetBsEui() == "" {
		return nil, status.Error(grpcerrors.GetGRPCCode(grpcerrors.ErrTokenBasestationEUIRequired),
			grpcerrors.ResolveErrorMessage(grpcerrors.ErrTokenBasestationEUIRequired))
	}
	eui := models.EUIFromString(req.GetBsEui())
	if eui == (models.EUI{}) {
		return nil, status.Error(grpcerrors.GetGRPCCode(grpcerrors.ErrTokenInvalidBasestationEUIFormat),
			grpcerrors.ResolveErrorMessage(grpcerrors.ErrTokenInvalidBasestationEUIFormat))
	}

	station, changed, err := s.basestationSvc.SetNetworkApproval(ctx, eui[:], req.GetApproved())
	if errors.Is(err, storage.ErrNotFound) {
		return nil, status.Error(grpcerrors.GetGRPCCode(grpcerrors.ErrTokenBaseStationNotFound),
			grpcerrors.ResolveErrorMessage(grpcerrors.ErrTokenBaseStationNotFound))
	}
	if errors.Is(err, storage.ErrStationCertificateMissing) {
		return nil, status.Error(grpcerrors.GetGRPCCode(grpcerrors.ErrTokenStationCertificateMissing),
			grpcerrors.ResolveErrorMessage(grpcerrors.ErrTokenStationCertificateMissing))
	}
	if err != nil {
		s.log.ErrorContext(ctx, LogFailedToSetNetworkApproval, logger.FieldEui, req.GetBsEui(), logger.FieldError, err)
		return nil, status.Error(grpcerrors.GetGRPCCode(grpcerrors.ErrTokenSetNetworkApprovalFailed),
			grpcerrors.ResolveErrorMessage(grpcerrors.ErrTokenSetNetworkApprovalFailed))
	}
	if changed {
		s.recordNetworkApproval(ctx, station)
	}
	return s.baseStationResponse(ctx, station)
}

// recordNetworkApproval files the approval change under the station's tenant,
// whose members see what happened to their station.
func (s *BaseStationHandlers) recordNetworkApproval(ctx context.Context, station *models.BaseStation) {
	stationEui := station.EUI.String()
	description := models.EventDescriptionBSNetworkApprovalWithdrawn
	if station.IsNetworkApproved {
		description = models.EventDescriptionBSNetworkApproved
	}
	s.audit.Record(ctx, audit.Event{
		TenantID:      station.TenantID,
		Category:      models.EventCategoryBaseStation,
		EventType:     models.EventTypeBSNetworkApprovalChanged,
		Title:         models.EventTitleBSNetworkApprovalChanged,
		Description:   fmt.Sprintf(description, stationEui),
		SourceType:    models.SourceTypeBaseStation,
		SourceName:    stationEui,
		BaseStationID: &station.ID,
		Details: map[string]any{
			bssci.EventKeyBsEui:                  stationEui,
			models.EventDetailKeyNetworkApproved: station.IsNetworkApproved,
		},
	})
}
