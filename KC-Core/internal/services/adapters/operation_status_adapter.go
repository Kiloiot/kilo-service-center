// Package adapters provides storage adapters bridging KC-DB to gRPC services.
package adapters

import (
	"context"
	"fmt"
	"time"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/bssci"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/interfaces"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

// DefaultOperationCategories provides event categories for endpoint operations
var DefaultOperationCategories = []string{
	models.EventCategoryEndpoint,
	models.EventCategoryProtocol,
	models.EventCategoryBSSCI,
	models.EventCategorySCACI,
}

// OperationStatusAdapter adapts interfaces.OperationStatusRepository for gRPC handlers.
// Provides simplified access with default categories and lookback window.
type OperationStatusAdapter struct {
	repo interfaces.OperationStatusRepository
	view EventView
}

const errWrapReadEndpointOperations = "read the operations of the endpoint"

// NewOperationStatusAdapter creates a new adapter for operation status queries.
func NewOperationStatusAdapter(repo interfaces.OperationStatusRepository, view EventView) *OperationStatusAdapter {
	return &OperationStatusAdapter{repo: repo, view: view}
}

// GetEndpointOperations retrieves recent operations for an endpoint.
// Uses default categories and lookback window from bssci constants.
func (a *OperationStatusAdapter) GetEndpointOperations(
	ctx context.Context,
	endpointID, tenantID int64,
	limit, offset int,
) ([]*models.SystemEvent, error) {
	stored, err := a.repo.GetEndpointOperationsByID(
		ctx,
		endpointID,
		tenantID,
		DefaultOperationCategories,
		time.Duration(bssci.OperationLookbackHours)*time.Hour,
		limit,
		offset,
	)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", errWrapReadEndpointOperations, err)
	}
	operations := make([]*models.SystemEvent, len(stored))
	for i := range stored {
		operations[i] = &stored[i]
	}
	return a.view.Events(ctx, tenantID, operations)
}
