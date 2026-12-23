package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/Kiloiot/kilo-service-center/KC-DB/storage"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
	"github.com/jmoiron/sqlx"
)

const sqlGetApplicationPacketCounter = `
	SELECT app_key_check, app_packet_cnt, packet_cnt, rx_time
	FROM application_packet_counters
	WHERE endpoint_id = $1 AND tenant_id = $2`

// sqlAdvanceApplicationPacketCounter records a counter only above the stored
// one of the same application key, so concurrent receptions advance it once.
const sqlAdvanceApplicationPacketCounter = `
	INSERT INTO application_packet_counters (endpoint_id, tenant_id, app_key_check, app_packet_cnt, packet_cnt, rx_time)
	VALUES ($1, $2, $3, $4, $5, $6)
	ON CONFLICT (endpoint_id) DO UPDATE
	SET tenant_id = EXCLUDED.tenant_id,
	    app_key_check = EXCLUDED.app_key_check,
	    app_packet_cnt = EXCLUDED.app_packet_cnt,
	    packet_cnt = EXCLUDED.packet_cnt,
	    rx_time = EXCLUDED.rx_time,
	    updated_at = NOW()
	WHERE application_packet_counters.tenant_id <> EXCLUDED.tenant_id
	   OR application_packet_counters.app_key_check <> EXCLUDED.app_key_check
	   OR application_packet_counters.app_packet_cnt < EXCLUDED.app_packet_cnt`

// ApplicationPacketCounterRepository stores the last application packet
// counter accepted from each endpoint.
type ApplicationPacketCounterRepository struct {
	db sqlx.ExtContext
}

// NewApplicationPacketCounterRepository creates the repository.
func NewApplicationPacketCounterRepository(db sqlx.ExtContext) *ApplicationPacketCounterRepository {
	return &ApplicationPacketCounterRepository{db: db}
}

// Get returns the endpoint's last accepted counter, or storage.ErrNotFound before the first one.
func (r *ApplicationPacketCounterRepository) Get(ctx context.Context, tenantID, endpointID int64) (*models.ApplicationPacketCounter, error) {
	counter := &models.ApplicationPacketCounter{EndpointID: endpointID, TenantID: tenantID}
	err := r.db.QueryRowxContext(ctx, sqlGetApplicationPacketCounter, endpointID, tenantID).
		Scan(&counter.AppKeyCheck, &counter.AppPacketCnt, &counter.PacketCnt, &counter.RxTime)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, storage.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %w", errWrapGetApplicationPacketCounter, err)
	}
	return counter, nil
}

// Advance records counter when it is above the stored counter of its
// application key, or starts a new key's count; false when the stored counter
// is not below it.
func (r *ApplicationPacketCounterRepository) Advance(ctx context.Context, counter *models.ApplicationPacketCounter) (bool, error) {
	result, err := r.db.ExecContext(ctx, sqlAdvanceApplicationPacketCounter,
		counter.EndpointID, counter.TenantID, counter.AppKeyCheck,
		counter.AppPacketCnt, counter.PacketCnt, counter.RxTime)
	if err != nil {
		return false, fmt.Errorf("%s: %w", errWrapAdvanceApplicationPacketCounter, err)
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("%s: %w", errWrapAdvanceApplicationPacketCounter, err)
	}
	return rows == 1, nil
}
