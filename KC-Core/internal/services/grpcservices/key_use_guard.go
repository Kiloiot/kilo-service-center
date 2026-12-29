package grpcservices

import (
	"context"
	"errors"
	"fmt"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/blueprint"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

// ErrRollingAndFixedKey refuses an endpoint on the new rules whose definition
// would use one application key for a rolling and a fixed key format.
var ErrRollingAndFixedKey = errors.New("one application key for a rolling and a fixed key format")

// errReadKeyUse reports a failed read of the key use of a definition.
var errReadKeyUse = errors.New("read the key use of the endpoint's definition")

// EndpointKeyUse tells which application keys the definition an endpoint follows needs.
type EndpointKeyUse interface {
	KeyUseOf(ctx context.Context, endpoint *models.EndPoint) (blueprint.KeyUse, error)
}

// requireOneKeyUse refuses to save an endpoint whose application key would
// serve a rolling and a fixed key format.
func requireOneKeyUse(ctx context.Context, uses EndpointKeyUse, endpoint *models.EndPoint) error {
	if !endpoint.RulesStatus.New() {
		return nil
	}
	use, err := uses.KeyUseOf(ctx, endpoint)
	if err != nil {
		return fmt.Errorf("%w: %w", errReadKeyUse, err)
	}
	if use.Mixed() {
		return ErrRollingAndFixedKey
	}
	return nil
}

// keyUseGuard saves an endpoint only when its application key serves one kind of key format.
type keyUseGuard struct {
	EndpointService
	uses EndpointKeyUse
}

// GuardEndpointKeyUse makes every save of an endpoint refuse a definition that would use one application key
// for a rolling and a fixed key format.
func GuardEndpointKeyUse(inner EndpointService, uses EndpointKeyUse) EndpointService {
	return &keyUseGuard{EndpointService: inner, uses: uses}
}

func (g *keyUseGuard) Create(ctx context.Context, endpoint *models.EndPoint) (*models.EndPoint, error) {
	if err := requireOneKeyUse(ctx, g.uses, endpoint); err != nil {
		return nil, err
	}
	return g.EndpointService.Create(ctx, endpoint)
}

func (g *keyUseGuard) CreateWithStatus(ctx context.Context, endpoint *models.EndPoint, status string) (*models.EndPoint, error) {
	if err := requireOneKeyUse(ctx, g.uses, endpoint); err != nil {
		return nil, err
	}
	return g.EndpointService.CreateWithStatus(ctx, endpoint, status)
}

func (g *keyUseGuard) Update(ctx context.Context, endpoint *models.EndPoint) (*models.EndPoint, error) {
	if err := requireOneKeyUse(ctx, g.uses, endpoint); err != nil {
		return nil, err
	}
	return g.EndpointService.Update(ctx, endpoint)
}

func (g *keyUseGuard) UpdateWithEUI(ctx context.Context, tenantID int64, oldEui []byte, endpoint *models.EndPoint) (*models.EndPoint, error) {
	if err := requireOneKeyUse(ctx, g.uses, endpoint); err != nil {
		return nil, err
	}
	return g.EndpointService.UpdateWithEUI(ctx, tenantID, oldEui, endpoint)
}

// attachedKeyUseGuard stores a pre-attached endpoint only when its application key serves one kind of key format.
type attachedKeyUseGuard struct {
	EndpointAttachmentService
	uses EndpointKeyUse
}

// GuardAttachedEndpointKeyUse is GuardEndpointKeyUse for the pre-attached save.
func GuardAttachedEndpointKeyUse(inner EndpointAttachmentService, uses EndpointKeyUse) EndpointAttachmentService {
	return &attachedKeyUseGuard{EndpointAttachmentService: inner, uses: uses}
}

func (g *attachedKeyUseGuard) CreateAttached(ctx context.Context, endpoint *models.EndPoint) (*models.EndPoint, error) {
	if err := requireOneKeyUse(ctx, g.uses, endpoint); err != nil {
		return nil, err
	}
	return g.EndpointAttachmentService.CreateAttached(ctx, endpoint)
}
