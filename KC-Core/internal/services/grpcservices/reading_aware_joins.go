package grpcservices

import (
	"context"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/bssci"
)

// OpenReadingsOfEndpoint reports whether copies of a reading of an endpoint, named by its id, are still being collected.
type OpenReadingsOfEndpoint interface {
	HasOpenReadingOfEndpoint(ctx context.Context, tenantID, endpointID int64) (bool, error)
}

// readingAwareJoins lets a reading that is being collected be decided before the join the station confirmed is written.
type readingAwareJoins struct {
	bssci.JoinReservations
	readings OpenReadingsOfEndpoint
}

// NewReadingAwareJoins wraps joins so that the confirmation of a reserved join waits for the open reading of the endpoint.
func NewReadingAwareJoins(joins bssci.JoinReservations, readings OpenReadingsOfEndpoint) bssci.JoinReservations {
	return &readingAwareJoins{JoinReservations: joins, readings: readings}
}

func (j *readingAwareJoins) CompleteJoin(ctx context.Context, join bssci.JoinCompletion) (bool, error) {
	if err := awaitDecision(ctx, func(ctx context.Context) (bool, error) {
		return j.readings.HasOpenReadingOfEndpoint(ctx, join.TenantID, join.EndpointID)
	}); err != nil {
		return false, err
	}
	return j.JoinReservations.CompleteJoin(ctx, join)
}
