package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/jmoiron/sqlx"

	"github.com/Kiloiot/kilo-service-center/KC-DB/internal/sqlcleanup"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
	"github.com/Kiloiot/kilo-service-center/pkg/clock"
	"github.com/Kiloiot/kilo-service-center/pkg/keycrypto"
)

const joinColumns = `id, tenant_id, endpoint_id, setup_number, attach_cnt, basestation_session_id, operation_id,
	status, session_key, attach_record, reserved_at, ended_at`

const (
	sqlReservedJoin = `SELECT ` + joinColumns + ` FROM pending_joins
		WHERE tenant_id = $1 AND endpoint_id = $2 AND status = 'reserved'`
	sqlInsertJoin = `
		INSERT INTO pending_joins (tenant_id, endpoint_id, setup_number, attach_cnt, basestation_session_id, operation_id,
			session_key, attach_record, reserved_at)
		SELECT $1, e.id, e.setup_number, $3, $4, $5, $6, $7, $8 FROM endpoints e WHERE e.tenant_id = $1 AND e.id = $2
		RETURNING ` + joinColumns
	sqlEndJoin = `UPDATE pending_joins SET status = $3, session_key = NULL, ended_at = $4
		WHERE tenant_id = $1 AND id = $2 AND status = 'reserved'`
	sqlCancelJoins = `UPDATE pending_joins SET status = $4, session_key = NULL, ended_at = $3
		WHERE tenant_id = $1 AND endpoint_id = $2 AND status = 'reserved'`
	sqlPurgeJoins = `DELETE FROM pending_joins WHERE ended_at < $1`
)

// PendingJoinRepository keeps the joins reserved for base station sessions. Its
// callers hold the endpoint row lock, so a reservation, a completion and a
// setup change of one endpoint never interleave.
type PendingJoinRepository struct {
	db     sqlx.ExtContext
	cipher keycrypto.Cipher
	clock  clock.Clock
}

// NewPendingJoinRepository creates the repository over a connection or a transaction.
func NewPendingJoinRepository(db sqlx.ExtContext, cipher keycrypto.Cipher, clk clock.Clock) *PendingJoinRepository {
	return &PendingJoinRepository{db: db, cipher: cipher, clock: clk}
}

// Reserve makes the join the endpoint's reservation: the same station session
// and operation get the reservation they already hold, a join with a higher
// attach counter replaces another station's, any other join is refused.
func (r *PendingJoinRepository) Reserve(ctx context.Context, in models.JoinReservation) (join *models.PendingJoin, err error) {
	held, err := r.Reserved(ctx, in.TenantID, in.EndpointID)
	switch {
	case errors.Is(err, storage.ErrNotFound):
	case err != nil:
		return nil, err
	case held.BaseStationSessionID == in.BaseStationSessionID && held.OperationID == in.OperationID:
		return held, nil
	case in.AttachCnt <= held.AttachCnt:
		return nil, storage.ErrJoinInProgress
	default:
		if err := r.end(ctx, held, models.JoinReplaced); err != nil {
			return nil, err
		}
	}
	sealed, err := encryptKeyMaterial(r.cipher, in.SessionKey)
	if err != nil {
		return nil, err
	}
	rows, err := r.db.QueryxContext(ctx, sqlInsertJoin, in.TenantID, in.EndpointID, in.AttachCnt,
		in.BaseStationSessionID, in.OperationID, sealed, in.AttachRecord, r.clock.Now())
	if err != nil {
		return nil, fmt.Errorf("%s: %w", errWrapReserveJoin, err)
	}
	defer sqlcleanup.CloseRows(rows, errWrapCloseReservedJoin, &err)
	if !rows.Next() {
		return nil, storage.ErrNotFound
	}
	return r.scan(rows)
}

// Reserved returns the endpoint's reservation, or storage.ErrNotFound.
func (r *PendingJoinRepository) Reserved(ctx context.Context, tenantID, endpointID int64) (join *models.PendingJoin, err error) {
	rows, err := r.db.QueryxContext(ctx, sqlReservedJoin, tenantID, endpointID)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", errWrapFindJoin, err)
	}
	defer sqlcleanup.CloseRows(rows, errWrapCloseFoundJoin, &err)
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return nil, fmt.Errorf("%s: %w", errWrapFindJoin, err)
		}
		return nil, storage.ErrNotFound
	}
	return r.scan(rows)
}

// HeldBy returns the endpoint's reservation when this station session and operation hold it, else storage.ErrJoinNotCurrent.
func (r *PendingJoinRepository) HeldBy(ctx context.Context, tenantID, endpointID, baseStationSessionID, operationID int64) (*models.PendingJoin, error) {
	held, err := r.Reserved(ctx, tenantID, endpointID)
	if errors.Is(err, storage.ErrNotFound) {
		return nil, storage.ErrJoinNotCurrent
	}
	if err != nil {
		return nil, err
	}
	if held.BaseStationSessionID != baseStationSessionID || held.OperationID != operationID {
		return nil, storage.ErrJoinNotCurrent
	}
	return held, nil
}

// Complete ends the reservation as completed and drops its key.
func (r *PendingJoinRepository) Complete(ctx context.Context, join *models.PendingJoin) error {
	return r.end(ctx, join, models.JoinCompleted)
}

func (r *PendingJoinRepository) end(ctx context.Context, join *models.PendingJoin, status models.JoinStatus) error {
	result, err := r.db.ExecContext(ctx, sqlEndJoin, join.TenantID, join.ID, status, r.clock.Now())
	if err != nil {
		return fmt.Errorf("%s: %w", errWrapEndJoin, err)
	}
	if ended, err := result.RowsAffected(); err != nil || ended == 0 {
		return storage.ErrJoinNotCurrent
	}
	return nil
}

// PurgeEnded deletes the joins that ended before the given time.
func (r *PendingJoinRepository) PurgeEnded(ctx context.Context, before time.Time) (int64, error) {
	result, err := r.db.ExecContext(ctx, sqlPurgeJoins, before)
	if err != nil {
		return 0, fmt.Errorf("%s: %w", errWrapPurgeJoins, err)
	}
	return result.RowsAffected()
}

func (r *PendingJoinRepository) scan(rows *sqlx.Rows) (*models.PendingJoin, error) {
	var (
		join       models.PendingJoin
		attachCnt  int64
		sealed     []byte
		endedAt    sql.NullTime
		statusText string
	)
	if err := rows.Scan(&join.ID, &join.TenantID, &join.EndpointID, &join.SetupNumber, &attachCnt,
		&join.BaseStationSessionID, &join.OperationID, &statusText, &sealed, &join.AttachRecord, &join.ReservedAt, &endedAt); err != nil {
		return nil, fmt.Errorf("%s: %w", errWrapFindJoin, err)
	}
	join.AttachCnt = uint32(attachCnt) // #nosec G115 -- the column holds 24 bits
	join.Status = models.JoinStatus(statusText)
	if endedAt.Valid {
		join.EndedAt = &endedAt.Time
	}
	if len(sealed) > 0 {
		key, err := decryptKeyMaterial(r.cipher, sealed)
		if err != nil {
			return nil, err
		}
		join.SessionKey = key
	}
	return &join, nil
}

// cancelPendingJoins ends the endpoint's reservation when its setup changed.
func cancelPendingJoins(ctx context.Context, q sqlx.ExecerContext, now time.Time, tenantID, endpointID int64) error {
	if _, err := q.ExecContext(ctx, sqlCancelJoins, tenantID, endpointID, now, models.JoinCancelled); err != nil {
		return fmt.Errorf("%s: %w", errWrapCancelJoins, err)
	}
	return nil
}
