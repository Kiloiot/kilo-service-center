package grpc

import (
	"context"

	"google.golang.org/protobuf/types/known/timestamppb"

	pb "github.com/Kiloiot/kilo-service-center/KC-Core/api/gen/kilocenter/v1"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/logger"
	"github.com/Kiloiot/kilo-service-center/KC-DB/common/validation"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/mioty"
)

// EndpointLastReadings tells, per endpoint EUI, the newest reading a station
// the caller may know heard, as the caller sees it.
type EndpointLastReadings interface {
	LatestReadings(ctx context.Context, tenantID int64, epEuis []uint64) (map[uint64]*mioty.ULDataMessage, error)
}

// showLastSignal sets the last signal of the endpoints: the signal of the
// newest reading the caller's own stations heard, with its arrival time. An
// endpoint none of them heard shows none, however recently another heard it.
func (s *EndpointHandlers) showLastSignal(ctx context.Context, tenantID int64, endpoints ...*pb.EndPoint) {
	if s.lastReadings == nil || len(endpoints) == 0 {
		return
	}
	euis := make([]uint64, 0, len(endpoints))
	byEui := make(map[uint64][]*pb.EndPoint, len(endpoints))
	for _, endpoint := range endpoints {
		key, err := validation.ParseEUI(endpoint.GetEpEui())
		if err != nil {
			continue
		}
		if _, seen := byEui[key]; !seen {
			euis = append(euis, key)
		}
		byEui[key] = append(byEui[key], endpoint)
	}
	latest, err := s.lastReadings.LatestReadings(ctx, tenantID, euis)
	if err != nil {
		s.log.WarnContext(ctx, LogLastSignalLookupFailed, logger.FieldTenantID, tenantID, logger.FieldError, err)
		return
	}
	for eui, msg := range latest {
		for _, endpoint := range byEui[eui] {
			endpoint.LastRssi = optionalDouble(&msg.RSSI)
			endpoint.LastSnr = optionalDouble(&msg.SNR)
			endpoint.LastEqSnr = optionalDouble(msg.EqSnr)
			endpoint.LastSignalAt = timestamppb.New(msg.ReceivedAt)
		}
	}
}
