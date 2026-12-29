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

// sqlReserveApplicationKeyCounter gives out the next number: the first is 0,
// and the one that reaches the maximum closes the counter. No row comes back
// for an unproven or exhausted counter.
const sqlReserveApplicationKeyCounter = `
	INSERT INTO application_key_counters (key_fingerprint, direction, last_number, status)
	VALUES ($1, $2, 0, $3::text)
	ON CONFLICT (key_fingerprint, direction) DO UPDATE
	SET last_number = application_key_counters.last_number + 1,
	    status = CASE WHEN application_key_counters.last_number + 1 = $5::bigint THEN $4::text ELSE $3::text END,
	    updated_at = NOW()
	WHERE application_key_counters.status = $3::text AND application_key_counters.last_number < $5::bigint
	RETURNING last_number, status`

const sqlReadApplicationKeyCounter = `
	SELECT last_number, status FROM application_key_counters WHERE key_fingerprint = $1 AND direction = $2`

const sqlMarkApplicationKeyUnproven = `
	INSERT INTO application_key_counters (key_fingerprint, direction, last_number, status)
	VALUES ($1, $2, 0, $3::text)
	ON CONFLICT (key_fingerprint, direction) DO UPDATE
	SET status = CASE WHEN application_key_counters.status = $4::text THEN $4::text ELSE $3::text END,
	    updated_at = NOW()`

// sqlProveApplicationKeyCounter opens a counter from a number that is not below the last used one; a key
// without a counter starts at the number.
const sqlProveApplicationKeyCounter = `
	INSERT INTO application_key_counters (key_fingerprint, direction, last_number, status)
	VALUES ($1, $2, $3::bigint, CASE WHEN $3::bigint = $6::bigint THEN $5::text ELSE $4::text END)
	ON CONFLICT (key_fingerprint, direction) DO UPDATE
	SET last_number = EXCLUDED.last_number,
	    status = EXCLUDED.status,
	    updated_at = NOW()
	WHERE application_key_counters.last_number <= EXCLUDED.last_number AND application_key_counters.status <> $5::text`

const sqlRequireNewApplicationKey = `
	UPDATE endpoints SET application_key_status = 'needs_new_key'
	WHERE tenant_id = $1 AND id = $2 AND application_key_status = 'ready'`

// ApplicationKeyCounterRepository hands out each packet counter number of an
// application key once. Built on a transaction, a number is spent only if the
// transaction commits.
type ApplicationKeyCounterRepository struct {
	db sqlx.ExtContext
}

// NewApplicationKeyCounterRepository creates the repository.
func NewApplicationKeyCounterRepository(db sqlx.ExtContext) *ApplicationKeyCounterRepository {
	return &ApplicationKeyCounterRepository{db: db}
}

// Reserve returns the next number under the key. A closed counter gives
// storage.ErrCounterExhausted, one whose last number is unknown gives
// storage.ErrCounterUnproven.
func (r *ApplicationKeyCounterRepository) Reserve(
	ctx context.Context, fingerprint models.KeyFingerprint, direction models.CounterDirection,
) (uint32, models.KeyCounterStatus, error) {
	var number int64
	var status models.KeyCounterStatus
	err := r.db.QueryRowxContext(ctx, sqlReserveApplicationKeyCounter, []byte(fingerprint), direction,
		models.KeyCounterOpen, models.KeyCounterExhausted, int64(models.MaxApplicationCounter)).Scan(&number, &status)
	if err == nil {
		return uint32(number), status, nil //nolint:gosec // G115: the CHECK constraint keeps it within 32 bits
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return 0, "", fmt.Errorf("%s: %w", errWrapReserveApplicationKeyCounter, err)
	}
	return 0, "", r.refusal(ctx, fingerprint, direction)
}

func (r *ApplicationKeyCounterRepository) refusal(
	ctx context.Context, fingerprint models.KeyFingerprint, direction models.CounterDirection,
) error {
	var last int64
	var status models.KeyCounterStatus
	if err := r.db.QueryRowxContext(ctx, sqlReadApplicationKeyCounter, []byte(fingerprint), direction).Scan(&last, &status); err != nil {
		return fmt.Errorf("%s: %w", errWrapReadApplicationKeyCounter, err)
	}
	if status == models.KeyCounterUnproven {
		return storage.ErrCounterUnproven
	}
	return storage.ErrCounterExhausted
}

// MarkUnproven records that another party may have used numbers under the
// key; it stays closed until Prove. An exhausted counter stays exhausted.
func (r *ApplicationKeyCounterRepository) MarkUnproven(
	ctx context.Context, fingerprint models.KeyFingerprint, direction models.CounterDirection,
) error {
	if _, err := r.db.ExecContext(ctx, sqlMarkApplicationKeyUnproven, []byte(fingerprint), direction,
		models.KeyCounterUnproven, models.KeyCounterExhausted); err != nil {
		return fmt.Errorf("%s: %w", errWrapMarkApplicationKeyUnproven, err)
	}
	return nil
}

// Prove reopens a counter from a number the endpoint is known to have
// accepted or the key's other party to have used; it never lowers the last number.
func (r *ApplicationKeyCounterRepository) Prove(
	ctx context.Context, fingerprint models.KeyFingerprint, direction models.CounterDirection, number uint32,
) error {
	result, err := r.db.ExecContext(ctx, sqlProveApplicationKeyCounter, []byte(fingerprint), direction, int64(number),
		models.KeyCounterOpen, models.KeyCounterExhausted, int64(models.MaxApplicationCounter))
	if err != nil {
		return fmt.Errorf("%s: %w", errWrapProveApplicationKeyCounter, err)
	}
	changed, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("%s: %w", errWrapProveApplicationKeyCounter, err)
	}
	if changed == 0 {
		return storage.ErrCounterBelowLast
	}
	return nil
}

// RequireNewKey marks the endpoint's application key as used up, so a new one has to be set.
func (r *ApplicationKeyCounterRepository) RequireNewKey(ctx context.Context, tenantID, endpointID int64) error {
	if _, err := r.db.ExecContext(ctx, sqlRequireNewApplicationKey, tenantID, endpointID); err != nil {
		return fmt.Errorf("%s: %w", errWrapRequireNewApplicationKey, err)
	}
	return nil
}
