package grpc

import (
	"context"

	"google.golang.org/grpc/status"

	grpcerrors "github.com/Kiloiot/kilo-service-center/KC-Core/pkg/grpc"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/logger"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/stationview"
)

// StationSight resolves which base stations a caller may know.
type StationSight interface {
	Sight(ctx context.Context, viewer stationview.Viewer, euis ...uint64) (stationview.Sight, error)
}

// callerSight resolves which of the stations the caller may know; a failed
// lookup is logged and fails the call with token.
func callerSight(ctx context.Context, stations StationSight, log logger.Logger, token string, tenantID int64, euis ...uint64) (stationview.Sight, error) {
	sight, err := stations.Sight(ctx, stationview.Caller(ctx, tenantID), euis...)
	if err != nil {
		log.ErrorContext(ctx, LogStationViewFailed, logger.FieldTenantIDSnake, tenantID, logger.FieldError, err)
		return stationview.Sight{}, status.Error(grpcerrors.GetGRPCCode(token), grpcerrors.ResolveErrorMessage(token))
	}
	return sight, nil
}
