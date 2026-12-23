package postgres

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/mioty"

	"github.com/Kiloiot/kilo-service-center/KC-DB/common/errors"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/queries"
	"github.com/Kiloiot/kilo-service-center/pkg/clock"
	"github.com/jmoiron/sqlx"
	"github.com/lib/pq"
)

// OperationStatusRepository measures lookback windows from the clock that stamps events, never NOW().
type OperationStatusRepository struct {
	db    *sqlx.DB
	clock clock.Clock
}

// NewOperationStatusRepository creates a new operation status repository.
func NewOperationStatusRepository(db *sqlx.DB, clk clock.Clock) *OperationStatusRepository {
	return &OperationStatusRepository{db: db, clock: clk}
}

// cutoff is the earliest event time inside a lookback window.
func (r *OperationStatusRepository) cutoff(lookback time.Duration) time.Time {
	return r.clock.Now().Add(-lookback)
}

// GetEndpointOperationsByID retrieves recent operations for an endpoint
// Searches across event data, title, and description fields
// Parameters:
//   - endpointID: The endpoint database ID
//   - tenantID: Tenant scope for security isolation
//   - categories: Event categories to include
//   - since: Lookback window
//   - limit: Maximum number of results
//   - offset: Pagination offset
func (r *OperationStatusRepository) GetEndpointOperationsByID(
	ctx context.Context,
	endpointID int64,
	tenantID int64,
	categories []string,
	since time.Duration,
	limit int,
	offset int,
) ([]models.SystemEvent, error) {
	// Resolve endpoint ID to EUI with tenant scoping
	var euiBytes []byte
	err := r.db.GetContext(ctx, &euiBytes,
		`SELECT ep_eui FROM endpoints WHERE id = $1 AND tenant_id = $2`,
		endpointID, tenantID)
	if err != nil {
		if err == sql.ErrNoRows {
			return nil, fmt.Errorf(errFmtEndpointNotFoundForTenant, errors.ErrNotFound)
		}
		return nil, fmt.Errorf("%w: %w", errors.ErrDatabase, err)
	}

	eui := mioty.OptionalEUI64FromBytes(euiBytes)
	if eui == nil {
		return nil, fmt.Errorf("%s: %w", errWrapPostgresOperationStatusGetEndpointOperationsInvalidEUI, errors.ErrNotFound)
	}
	euiHex := mioty.FormatEUI64(*eui)

	// Search events by hex EUI (matches original handler behavior)
	var events []models.SystemEvent
	err = r.db.SelectContext(
		ctx,
		&events,
		queries.SQLEndpointOperationEvents,
		pq.Array(categories),
		r.cutoff(since),
		euiHex,
		limit,
		offset,
		tenantID,
	)
	if err != nil {
		if err == sql.ErrNoRows {
			return []models.SystemEvent{}, nil // Return empty slice, not error
		}
		return nil, fmt.Errorf("%w: %w", errors.ErrDatabase, err)
	}

	return events, nil
}
