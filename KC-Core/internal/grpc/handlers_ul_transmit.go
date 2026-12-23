package grpc

import (
	"context"
	"errors"
	"math"
	"strconv"

	"google.golang.org/grpc/status"

	pb "github.com/Kiloiot/kilo-service-center/KC-Core/api/gen/kilocenter/v1"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/bssci"
	grpcerrors "github.com/Kiloiot/kilo-service-center/KC-Core/pkg/grpc"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/logger"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/scheduler"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/mioty"
)

// ULTransmitHandlers serves SendULTransmit, the uplink transmission a
// service center asks a base station for (BSSCI §5.11).
type ULTransmitHandlers struct {
	scheduler scheduler.ULTransmitScheduler
	log       logger.Logger
}

// ULTransmitHandlerDeps wires ULTransmitHandlers; every entry is required.
type ULTransmitHandlerDeps struct {
	Scheduler scheduler.ULTransmitScheduler
}

// NewULTransmitHandlers validates the group and builds it.
func NewULTransmitHandlers(d ULTransmitHandlerDeps, log logger.Logger) (*ULTransmitHandlers, error) {
	if d.Scheduler == nil {
		return nil, errors.New(errMsgUlTransmitCannotBeNil)
	}
	return &ULTransmitHandlers{scheduler: d.Scheduler, log: log}, nil
}

// ulTransmitTarget is the endpoint a SendULTransmit request names and the
// base station it asks for, nil when the service center chooses.
type ulTransmitTarget struct {
	epEUI uint64
	bsEUI *uint64
}

// SendULTransmit sends a ulDataTx for an endpoint the caller owns through one
// of the caller's own base stations, by the same check SCACI ulDataTx uses.
func (s *ULTransmitHandlers) SendULTransmit(ctx context.Context, req *pb.SendULTransmitRequest) (*pb.SendULTransmitResponse, error) {
	tenantID, err := GetTenantFromContext(ctx)
	if err != nil {
		return nil, err
	}
	s.log.InfoContext(ctx, LogSendULTransmitRequestReceived, logger.FieldEpEuiSnake, req.EpEui, logger.FieldTenantIDSnake, tenantID,
		logger.FieldPacketCntSnake, req.PacketCnt, logger.FieldUserDataLenSnake, len(req.UserData))
	target, err := parseULTransmitTarget(tenantID, req)
	if err != nil {
		return nil, err
	}
	if err := checkULTransmitIdentity(req); err != nil {
		return nil, err
	}
	shAddr, format, err := ulTransmitWidths(req)
	if err != nil {
		return nil, err
	}
	transmit := &mioty.ULDataTransmit{
		BsEui: target.bsEUI, EpEui: target.epEUI, ShAddr: shAddr, PacketCnt: req.PacketCnt,
		UserData: mioty.UplinkUserData(req.UserData), Profile: &req.Profile, Format: &format,
	}
	copy(transmit.NwkSnKey[:], req.NwkSnKey)
	opID, bsEui, err := s.scheduler.ScheduleULDataTransmit(ctx, tenantID, transmit, target.bsEUI)
	if err != nil {
		return nil, s.scheduleStatus(ctx, err)
	}
	s.log.InfoContext(ctx, LogULTransmitQueuedSuccessfully, logger.FieldTenantIDSnake, tenantID, logger.FieldEpEuiSnake, req.EpEui,
		logger.FieldBsEuiSnake, mioty.FormatEUI64(bsEui), logger.FieldPacketCntSnake, req.PacketCnt, logger.FieldOperationIDSnake, opID)
	return &pb.SendULTransmitResponse{Id: strconv.FormatInt(opID, 10), Status: grpcerrors.StatusQueued, Message: grpcerrors.MsgULTransmitQueued}, nil
}

// scheduleStatus maps a failed ulDataTx to the status the client receives;
// another tenant's endpoint or station is answered as an unknown one.
func (s *ULTransmitHandlers) scheduleStatus(ctx context.Context, err error) error {
	var token string
	switch {
	case errors.Is(err, bssci.ErrULUserDataTooLong):
		token = grpcerrors.ErrTokenULPayloadTooLarge
	case errors.Is(err, bssci.ErrEndpointNotOwned):
		token = grpcerrors.ErrTokenEndpointNotFound
	case errors.Is(err, bssci.ErrBaseStationTenantMismatch), errors.Is(err, scheduler.ErrSchedulerResourceMissing):
		token = grpcerrors.ErrTokenBaseStationNotFound
	case errors.Is(err, scheduler.ErrSchedulerNoResources):
		token = grpcerrors.ErrTokenNoBaseStationsConnected
	default:
		s.log.ErrorContext(ctx, LogFailedToSendULTransmit, logger.FieldError, err)
		token = grpcerrors.ErrTokenULTransmitFailed
	}
	return status.Error(grpcerrors.GetGRPCCode(token), grpcerrors.ResolveErrorMessage(token))
}

// parseULTransmitTarget reads the endpoint and the base station a request
// names; a tenant the request states must be the caller's.
func parseULTransmitTarget(tenantID int64, req *pb.SendULTransmitRequest) (ulTransmitTarget, error) {
	var target ulTransmitTarget
	if req.TenantId != "" && req.TenantId != strconv.FormatInt(tenantID, 10) {
		return target, status.Error(grpcerrors.GetGRPCCode(grpcerrors.ErrTokenTenantAccessDenied),
			grpcerrors.ResolveErrorMessage(grpcerrors.ErrTokenTenantAccessDenied))
	}
	epEUI, err := requiredEUIBytes(req.EpEui, grpcerrors.ErrTokenEndpointEUIRequired, grpcerrors.ErrTokenInvalidEndpointEUIFormat)
	if err != nil {
		return target, err
	}
	target.epEUI = mioty.EUI64FromBytes(epEUI)
	bsEUI, err := optionalEUIBytes(req.BsEui, grpcerrors.ErrTokenInvalidBasestationEUIFormat)
	if err != nil || bsEUI == nil {
		return target, err
	}
	station := mioty.EUI64FromBytes(bsEUI)
	target.bsEUI = &station
	return target, nil
}

// checkULTransmitIdentity refuses a network session key that is not one and
// the zero short address. Empty user data is allowed: a control telegram
// carries none (BSSCI §5.11.1).
func checkULTransmitIdentity(req *pb.SendULTransmitRequest) error {
	token := ""
	switch {
	case len(req.NwkSnKey) != endpointKeyLen:
		token = grpcerrors.ErrTokenNwkSnKeyLength
	case req.ShAddr == 0:
		token = grpcerrors.ErrTokenShortAddressZero
	default:
		return nil
	}
	return status.Error(grpcerrors.GetGRPCCode(token), grpcerrors.ResolveErrorMessage(token))
}

// ulTransmitWidths narrows the short address to 16 bits and the format to 8.
func ulTransmitWidths(req *pb.SendULTransmitRequest) (uint16, uint8, error) {
	if req.ShAddr > math.MaxUint16 {
		return 0, 0, status.Error(grpcerrors.GetGRPCCode(grpcerrors.ErrTokenShortAddressOverflow),
			grpcerrors.ResolveErrorMessage(grpcerrors.ErrTokenShortAddressOverflow))
	}
	if req.Format > math.MaxUint8 {
		return 0, 0, status.Error(grpcerrors.GetGRPCCode(grpcerrors.ErrTokenFormatOverflow),
			grpcerrors.ResolveErrorMessage(grpcerrors.ErrTokenFormatOverflow))
	}
	return uint16(req.ShAddr), uint8(req.Format), nil
}
