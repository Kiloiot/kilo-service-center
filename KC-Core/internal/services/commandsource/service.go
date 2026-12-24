// Package commandsource records who protects the commands sent to an endpoint's application key.
package commandsource

import (
	"context"
	"errors"

	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/mioty"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

// ErrInvalidSource refuses a decision that names no source, an application center without its EUI, or KiloCenter with one.
var ErrInvalidSource = errors.New("invalid command source")

var errMissingDependency = errors.New("command source service needs endpoints and a store")

// Endpoints reads one endpoint of a tenant.
type Endpoints interface {
	GetByEUI(ctx context.Context, tenantID int64, eui []byte) (*models.EndPoint, error)
}

// Store records a decision under the endpoint's lock.
type Store interface {
	Decide(ctx context.Context, decision models.CommandSourceDecision) (*models.CommandSource, error)
}

// Request is what an administrator decides.
type Request struct {
	Type models.SourceType
	// ACEUI names the application center; zero for KiloCenter.
	ACEUI uint64
	// LastUsedNumber is the last downlink counter number used under the key; nil when not known.
	LastUsedNumber *uint32
}

// Service decides who protects an endpoint's commands.
type Service struct {
	endpoints Endpoints
	store     Store
}

// NewService creates the service; every dependency is required.
func NewService(endpoints Endpoints, store Store) (*Service, error) {
	if endpoints == nil || store == nil {
		return nil, errMissingDependency
	}
	return &Service{endpoints: endpoints, store: store}, nil
}

// Set records the decision for the endpoint of the tenant; an endpoint of another tenant is storage.ErrNotFound.
func (s *Service) Set(ctx context.Context, tenantID int64, eui models.EUI, request Request) (*models.CommandSource, error) {
	decision := models.CommandSourceDecision{TenantID: tenantID, Type: request.Type, LastUsedNumber: request.LastUsedNumber}
	switch {
	case request.Type == models.SourceApplicationCenter && request.ACEUI != 0:
		decision.ACEUI = mioty.EUI64Bytes(request.ACEUI)
	case request.Type == models.SourceKiloCenter && request.ACEUI == 0:
	default:
		return nil, ErrInvalidSource
	}
	endpoint, err := s.endpoints.GetByEUI(ctx, tenantID, eui[:])
	if err != nil {
		return nil, err
	}
	decision.EndpointID = endpoint.ID
	return s.store.Decide(ctx, decision)
}
