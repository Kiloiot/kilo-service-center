package postgres

import (
	"context"
	"fmt"
	"time"

	"github.com/lib/pq"

	"github.com/Kiloiot/kilo-service-center/KC-DB/internal/sqlcleanup"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/mioty"
)

// sqlReturningReleased names each downlink a release returned to pending. The
// releases take only reserved and queued rows: a downlink its station was
// asked to drop stays revoking until it is settled, so a reconnect never
// makes an overdue downlink dispatchable again.
const sqlReturningReleased = ` RETURNING id, que_id, tenant_id, organization_id, ep_eui`

// sqlBurnReleasedAttempts ends, in the statement that frees a command, the attempt that was handed over for it:
// the station that held it no longer does, and no answer will come for that attempt.
const sqlBurnReleasedAttempts = `
	), burned AS (
		UPDATE downlink_transmissions a SET status = 'burned', updated_at = NOW()
		FROM released WHERE a.downlink_id = released.id AND a.status = 'handed_over'
	)
	SELECT que_id, tenant_id, organization_id, ep_eui FROM released`

// releasing wraps a release statement so that the attempts of the commands it frees end with it.
func releasing(update string) string {
	return `WITH released AS (` + update + sqlBurnReleasedAttempts
}

// ReleaseStationReservations returns to pending every downlink the base
// station holds reserved, except the rows whose service center queue ids are
// kept, clearing the station as their holder, and returns the rows it
// released. que_id is unique across the installation, so the kept ids
// identify rows of every tenant the station carried.
func (r *DownlinkReservations) ReleaseStationReservations(ctx context.Context, bsEUI uint64, keepQueIDs []int64) ([]storage.PendingDownlink, error) {
	keep := keepQueIDs
	if keep == nil {
		keep = []int64{}
	}
	return r.release(ctx, errWrapReleaseStationReservations, releasing(`
		UPDATE downlink_queue
		SET status = $1, bs_eui = NULL, acknowledged_at = NULL, attempts = attempts + 1, updated_at = $5
		WHERE status = $2 AND bs_eui = $3 AND NOT (que_id = ANY($4))
`+sqlReturningReleased),
		mioty.DLQueueStatusPending, mioty.DLQueueStatusReserved, mioty.EUI64Bytes(bsEUI), pq.Array(keep), r.clock.Now())
}

// ReleaseStationQueue returns to pending every downlink queued at the base
// station, whichever tenant owns it, clearing the station as its holder, and
// returns the rows it released.
func (r *DownlinkReservations) ReleaseStationQueue(ctx context.Context, bsEUI uint64) ([]storage.PendingDownlink, error) {
	return r.release(ctx, errWrapReleaseStationQueue, releasing(`
		UPDATE downlink_queue
		SET status = $1, bs_eui = NULL, acknowledged_at = NULL, attempts = attempts + 1, updated_at = $4
		WHERE status = $2 AND bs_eui = $3`+sqlReturningReleased),
		mioty.DLQueueStatusPending, mioty.DLQueueStatusQueued, mioty.EUI64Bytes(bsEUI), r.clock.Now())
}

// ReleaseEndpointAtStation returns to pending the tenant's downlinks for the
// endpoint that are queued at the base station and were sent to it no later
// than sentBy, clearing the station as their holder, and returns the rows it
// released. A queued row without a recorded send time predates it.
func (r *DownlinkReservations) ReleaseEndpointAtStation(ctx context.Context, tenantID int64, epEUI, bsEUI uint64, sentBy time.Time) ([]storage.PendingDownlink, error) {
	return r.release(ctx, errWrapReleaseEndpointAtStation, releasing(`
		UPDATE downlink_queue
		SET status = $1, bs_eui = NULL, acknowledged_at = NULL, attempts = attempts + 1, updated_at = $7
		WHERE tenant_id = $2 AND ep_eui = $3 AND bs_eui = $4 AND status = $5
		  AND (tx_time IS NULL OR tx_time <= $6)`+sqlReturningReleased),
		mioty.DLQueueStatusPending, tenantID, mioty.EUI64Bytes(epEUI), mioty.EUI64Bytes(bsEUI),
		mioty.DLQueueStatusQueued, sentBy.UnixNano(), r.clock.Now())
}

// ListHeldElsewhere returns the tenant's downlinks for the endpoint that are
// queued at a base station other than servingBsEUI.
func (r *DownlinkReservations) ListHeldElsewhere(ctx context.Context, tenantID int64, epEUI, servingBsEUI uint64) (held []storage.HeldDownlink, err error) {
	rows, err := r.db.QueryxContext(ctx, `
		SELECT que_id, bs_eui FROM downlink_queue
		WHERE tenant_id = $1 AND ep_eui = $2 AND status = $3 AND bs_eui IS NOT NULL AND bs_eui <> $4
		ORDER BY que_id`,
		tenantID, mioty.EUI64Bytes(epEUI), mioty.DLQueueStatusQueued, mioty.EUI64Bytes(servingBsEUI))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", errWrapListHeldElsewhere, err)
	}
	defer sqlcleanup.CloseRows(rows, errWrapListHeldElsewhere, &err)
	for rows.Next() {
		var downlink storage.HeldDownlink
		var bsEUI []byte
		if err := rows.Scan(&downlink.QueID, &bsEUI); err != nil {
			return nil, fmt.Errorf("%s: %w", errWrapListHeldElsewhere, err)
		}
		downlink.BsEUI = mioty.EUI64FromBytes(bsEUI)
		held = append(held, downlink)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("%s: %w", errWrapListHeldElsewhere, err)
	}
	return held, nil
}

// ReleaseRelocated returns to pending the tenant's downlink queID while it is
// still queued or reserved at bsEUI, clearing the station as its holder, and returns it;
// nothing when another outcome reached the row first.
func (r *DownlinkReservations) ReleaseRelocated(ctx context.Context, tenantID, queID int64, bsEUI uint64) ([]storage.PendingDownlink, error) {
	return r.release(ctx, errWrapReleaseRelocated, releasing(`
		UPDATE downlink_queue
		SET status = $1, bs_eui = NULL, acknowledged_at = NULL, attempts = attempts + 1, updated_at = $6
		WHERE tenant_id = $2 AND que_id = $3 AND bs_eui = $4 AND status = ANY($5)`+sqlReturningReleased),
		mioty.DLQueueStatusPending, tenantID, queID, mioty.EUI64Bytes(bsEUI),
		pq.Array([]mioty.DLQueueStatus{mioty.DLQueueStatusQueued, mioty.DLQueueStatusReserved}), r.clock.Now())
}

// release runs a release statement and reads the rows it returned to pending.
func (r *DownlinkReservations) release(ctx context.Context, wrap, query string, args ...interface{}) (released []storage.PendingDownlink, err error) {
	rows, err := r.db.QueryxContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", wrap, err)
	}
	defer sqlcleanup.CloseRows(rows, wrap, &err)
	return scanPendingDownlinks(rows, wrap)
}
