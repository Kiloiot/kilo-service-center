package grpcservices

import (
	"context"
	"fmt"
	"time"

	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/mioty"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

const (
	// openReadingPoll is how often a waiting change looks again.
	openReadingPoll = 50 * time.Millisecond
	// openReadingLimit is the collection time and as much again for the decision; a change goes ahead after it.
	openReadingLimit = 2 * mioty.TransmissionCollectionInterval

	errWrapAwaitOpenReading = "wait for the open reading of the endpoint"
)

// OpenReadings reports whether copies of a reading of an endpoint are still being collected.
type OpenReadings interface {
	HasOpenReading(ctx context.Context, tenantID int64, eui []byte) (bool, error)
}

// readingAwareStore lets a reading that is being collected be decided before its endpoint changes or goes.
type readingAwareStore struct {
	EndpointStore
	readings OpenReadings
}

// NewReadingAwareStore wraps store so that changes and removals wait for the open reading of the endpoint.
func NewReadingAwareStore(store EndpointStore, readings OpenReadings) EndpointStore {
	return &readingAwareStore{EndpointStore: store, readings: readings}
}

func (s *readingAwareStore) Update(ctx context.Context, endpoint *models.EndPoint) error {
	if err := s.awaitDecision(ctx, endpoint.TenantID, endpoint.EUI[:]); err != nil {
		return err
	}
	return s.EndpointStore.Update(ctx, endpoint)
}

func (s *readingAwareStore) UpdateWithEUI(ctx context.Context, tenantID int64, oldEui []byte, endpoint *models.EndPoint) (*models.EndPoint, error) {
	if err := s.awaitDecision(ctx, tenantID, oldEui); err != nil {
		return nil, err
	}
	return s.EndpointStore.UpdateWithEUI(ctx, tenantID, oldEui, endpoint)
}

func (s *readingAwareStore) DeleteByTenant(ctx context.Context, tenantID int64, eui []byte) (int64, error) {
	if err := s.awaitDecision(ctx, tenantID, eui); err != nil {
		return 0, err
	}
	return s.EndpointStore.DeleteByTenant(ctx, tenantID, eui)
}

func (s *readingAwareStore) awaitDecision(ctx context.Context, tenantID int64, eui []byte) error {
	return awaitDecision(ctx, func(ctx context.Context) (bool, error) { return s.readings.HasOpenReading(ctx, tenantID, eui) })
}

// awaitDecision polls until no reading is open or the limit passes; it holds only the caller's goroutine.
func awaitDecision(ctx context.Context, hasOpenReading func(context.Context) (bool, error)) error {
	limit := time.After(openReadingLimit)
	for {
		open, err := hasOpenReading(ctx)
		if err != nil {
			return fmt.Errorf("%s: %w", errWrapAwaitOpenReading, err)
		}
		if !open {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("%s: %w", errWrapAwaitOpenReading, ctx.Err())
		case <-limit:
			return nil
		case <-time.After(openReadingPoll):
		}
	}
}
