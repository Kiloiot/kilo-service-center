package bssciservices

import (
	"context"
	"fmt"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/blueprint"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

// EndpointDefinitions finds the payload definition an endpoint uses; nil when there is none.
type EndpointDefinitions interface {
	ResolveIgnoringMode(ctx context.Context, tenantID int64, endpoint *models.EndPoint) (*models.Blueprint, error)
}

// DefinitionKeyUse reads the keys the definition an endpoint follows needs.
type DefinitionKeyUse struct {
	definitions EndpointDefinitions
	endpoints   EndpointProvisioningReader
}

// NewDefinitionKeyUse creates the reader of the application keys an endpoint's definition needs.
func NewDefinitionKeyUse(definitions EndpointDefinitions, endpoints EndpointProvisioningReader) (*DefinitionKeyUse, error) {
	if definitions == nil {
		return nil, errNilEndpointDefinitions
	}
	if endpoints == nil {
		return nil, errNilProvisioningReader
	}
	return &DefinitionKeyUse{definitions: definitions, endpoints: endpoints}, nil
}

// KeyUseOf reads the key use of the definition the endpoint follows; a zero value when it has none.
func (d *DefinitionKeyUse) KeyUseOf(ctx context.Context, endpoint *models.EndPoint) (blueprint.KeyUse, error) {
	definition, err := d.definitions.ResolveIgnoringMode(ctx, endpoint.TenantID, endpoint)
	if err != nil {
		return blueprint.KeyUse{}, err
	}
	if definition == nil {
		return blueprint.KeyUse{}, nil
	}
	spec, err := blueprint.ParseSpec(definition.SpecJSON)
	if err != nil {
		return blueprint.KeyUse{}, fmt.Errorf("%w: %w", errParseDefinition, err)
	}
	return spec.KeyUse(), nil
}

// KeyUseOfEndpoint reads the key use of the definition the stored endpoint follows.
func (d *DefinitionKeyUse) KeyUseOfEndpoint(ctx context.Context, tenantID, endpointID int64) (blueprint.KeyUse, error) {
	endpoint, err := d.endpoints.GetByID(ctx, endpointID, tenantID)
	if err != nil {
		return blueprint.KeyUse{}, fmt.Errorf("%w: %w", errLoadEndpointProvisioning, err)
	}
	return d.KeyUseOf(ctx, endpoint)
}
