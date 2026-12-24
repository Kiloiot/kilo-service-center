package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"

	"github.com/Kiloiot/kilo-service-center/KC-DB/internal/sqlcleanup"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/mioty"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

const sqlDownlinkSource = `SELECT source_type, source_revision, COALESCE(hold_reason, '') FROM downlink_queue WHERE id = $1`

const sqlHoldDownlink = `
	UPDATE downlink_queue SET hold_reason = $3
	WHERE tenant_id = $1 AND que_id = $2 AND status = 'pending' AND hold_reason IS DISTINCT FROM $3`

const sqlClearDownlinkHold = `
	UPDATE downlink_queue SET hold_reason = NULL
	WHERE tenant_id = $1 AND que_id = $2 AND status = 'pending' AND hold_reason IS NOT NULL`

// LockNextPendingDownlink selects the first pending command of an endpoint in the order of a downlink window and
// holds its row until the transaction ends, without reserving it; a row someone else is editing is waited for, so no later command overtakes it. Nothing pending is storage.ErrNotFound.
func (r *DownlinkReservations) LockNextPendingDownlink(ctx context.Context, tenantID int64, epEUI []byte) (*storage.DownlinkMessage, error) {
	pending, err := r.LockPendingDownlinks(ctx, tenantID, epEUI, 1)
	if err != nil {
		return nil, err
	}
	return pending[0], nil
}

// LockPendingDownlinks selects the first limit pending commands of an endpoint in the order of a downlink window and
// holds their rows until the transaction ends, without reserving them; a row someone else is editing is waited for.
// Nothing pending is storage.ErrNotFound.
func (r *DownlinkReservations) LockPendingDownlinks(ctx context.Context, tenantID int64, epEUI []byte, limit int) (pending []*storage.DownlinkMessage, err error) {
	query := `SELECT ` + downlinkQueueColumns + `
		FROM downlink_queue
		WHERE tenant_id = $1 AND ep_eui = $2 AND status = $3 AND ` + downlinkNotExpired(reserveNextNowParam) + `
		ORDER BY priority DESC, created_at ASC
		LIMIT $5
		FOR UPDATE`
	rows, err := r.db.QueryxContext(ctx, query, tenantID, epEUI, mioty.DLQueueStatusPending, r.clock.Now(), limit)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", errWrapLockPendingDownlink, err)
	}
	defer sqlcleanup.CloseRows(rows, errWrapLockPendingDownlink, &err)
	for rows.Next() {
		dl, err := scanDownlinkQueueRow(rows)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", errWrapLockPendingDownlink, err)
		}
		pending = append(pending, dl)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("%s: %w", errWrapLockPendingDownlink, err)
	}
	if len(pending) == 0 {
		return nil, storage.ErrNotFound
	}
	for _, dl := range pending {
		if err := r.readSource(ctx, dl); err != nil {
			return nil, err
		}
	}
	return pending, nil
}

func (r *DownlinkReservations) readSource(ctx context.Context, dl *storage.DownlinkMessage) error {
	var revision sql.NullInt64
	if err := r.db.QueryRowxContext(ctx, sqlDownlinkSource, dl.ID).Scan(&dl.SourceType, &revision, &dl.HoldReason); err != nil {
		return fmt.Errorf("%s: %w", errWrapReadDownlinkSource, err)
	}
	if revision.Valid {
		dl.SourceRevision = &revision.Int64
	}
	return nil
}

// ReserveLockedDownlink moves the command LockNextPendingDownlink returned to reserved for the station.
func (r *DownlinkReservations) ReserveLockedDownlink(ctx context.Context, dl *storage.DownlinkMessage, tenantID int64, bsEUI uint64) error {
	return r.reserveSelected(ctx, dl.QueID, tenantID, bsEUI, r.clock.Now())
}

// SetHold names why a pending command waits; an empty reason lifts it.
func (r *DownlinkReservations) SetHold(ctx context.Context, tenantID, queID int64, reason models.HoldReason) error {
	var err error
	if reason == "" {
		_, err = r.db.ExecContext(ctx, sqlClearDownlinkHold, tenantID, queID)
	} else {
		_, err = r.db.ExecContext(ctx, sqlHoldDownlink, tenantID, queID, reason)
	}
	if err != nil {
		return fmt.Errorf("%s: %w", errWrapHoldPendingDownlinks, err)
	}
	return nil
}

func ignoreNotFound(err error) error {
	if errors.Is(err, storage.ErrNotFound) {
		return nil
	}
	return err
}

func itoa(id int64) string { return strconv.FormatInt(id, 10) }
