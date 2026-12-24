package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/jmoiron/sqlx"

	"github.com/Kiloiot/kilo-service-center/KC-DB/storage"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

const downlinkAttemptColumns = `id, tenant_id, downlink_id, attempt, endpoint_id, setup_number, session_number, format, crypto_mode,
	COALESCE(key_fingerprint, '\x'::bytea) AS key_fingerprint, counter_kind, counter, source_revision, payload, latest_handover_at, bs_eui, station_operation, status,
	station_accepted_at, radio_sent_at, endpoint_acknowledged_at, executed_at, created_at`

// sqlInsertDownlinkAttempt numbers the attempt one above the command's last; the number never repeats.
const sqlInsertDownlinkAttempt = `
	INSERT INTO downlink_transmissions (
		tenant_id, downlink_id, attempt, endpoint_id, setup_number, session_number, format, crypto_mode,
		key_fingerprint, counter_kind, counter, source_revision, payload, latest_handover_at)
	VALUES ($1, $2, (SELECT COALESCE(MAX(attempt), 0) + 1 FROM downlink_transmissions WHERE downlink_id = $2),
		$3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)
	RETURNING id, attempt, created_at`

const sqlLatestDownlinkAttempt = `
	SELECT ` + downlinkAttemptColumns + ` FROM downlink_transmissions
	WHERE tenant_id = $1 AND downlink_id = $2 ORDER BY attempt DESC LIMIT 1`

const sqlRecordAttemptOperation = `
	UPDATE downlink_transmissions SET station_operation = $3, updated_at = NOW() WHERE tenant_id = $1 AND id = $2`

// sqlAttemptStands is the condition on attempt row a that what it was prepared against still holds: the endpoint is
// on the new rules in the same setup and session, a base station session confirmed holding it, and the command's
// source has not changed. FOR SHARE makes a handover wait for a change of the endpoint that is under way. One
// definition for the handover and for the resume of a command already written.
func sqlAttemptStands(stationSessionParam string) string {
	return fmt.Sprintf(sqlAttemptStandsFmt, sqlStationHoldsEndpoint(stationSessionParam))
}

const sqlAttemptStandsFmt = `EXISTS (SELECT 1 FROM endpoints e
	              WHERE e.tenant_id = a.tenant_id AND e.id = a.endpoint_id AND e.rules_status = 'active'
	                AND e.setup_number = a.setup_number AND e.session_number = a.session_number
	                AND %s
	              FOR SHARE)
	  AND (a.key_fingerprint IS NULL
	       OR COALESCE((SELECT cs.revision FROM command_sources cs
	                    WHERE cs.endpoint_id = a.endpoint_id AND cs.key_fingerprint = a.key_fingerprint), 0)
	          = COALESCE(a.source_revision, 0))`

// sqlHandOverAttempt hands an attempt over only while what it was prepared against still holds.
var sqlHandOverAttempt = `
	UPDATE downlink_transmissions a SET status = $4, bs_eui = $3, updated_at = NOW()
	WHERE a.tenant_id = $1 AND a.id = $2 AND a.status = $5
	  AND ` + sqlAttemptStands("$6")

// sqlResumeStands tells whether the attempt a stored dlDataQue carries may still be written again: it is still
// handed over, its window can still be reached, and what it was prepared against still holds. An attempt whose
// operation was not recorded before a crash is still the one the command was last written with. Without an attempt
// the command was written under the previous rules and stands only while its endpoint follows them and the station may still hold it.
var sqlResumeStands = `
	SELECT CASE WHEN a.id IS NULL THEN owner.rules_status = 'previous' AND q.status IN ('reserved', 'queued', 'revoking')
	       ELSE a.status = $6 AND (a.latest_handover_at IS NULL OR a.latest_handover_at > $4) AND ` + sqlAttemptStands("$5") + ` END
	FROM downlink_queue q
	JOIN endpoints owner ON owner.tenant_id = q.tenant_id AND owner.ep_eui = q.ep_eui
	LEFT JOIN LATERAL (
	    SELECT t.* FROM downlink_transmissions t
	    WHERE t.tenant_id = q.tenant_id AND t.downlink_id = q.id AND t.bs_eui = $3
	      AND (t.station_operation = $2 OR t.station_operation IS NULL)
	    ORDER BY t.attempt DESC LIMIT 1) a ON TRUE
	WHERE q.tenant_id = $1 AND q.que_id = $7`

// sqlBurnStalePrepared burns attempts that stayed prepared and returns their commands to pending: a prepared
// attempt was never written, so this is always safe.
const sqlBurnStalePrepared = `
	WITH burned AS (
		UPDATE downlink_transmissions SET status = 'burned', updated_at = NOW()
		WHERE status = 'prepared' AND created_at < $1 RETURNING downlink_id)
	UPDATE downlink_queue q SET status = 'pending', bs_eui = NULL, updated_at = NOW()
	FROM burned WHERE q.id = burned.downlink_id AND q.status = 'reserved'`

// sqlSettleAttempts brings the newest attempt of every command that was handed over to a station in line with
// what the queue row recorded from the station's answers: acceptance, radio result, the endpoint's acknowledgment.
// A command still held stays handed over; one that was sent or reported expired or invalid is settled; one the
// station no longer holds and never sent ends burned. A settled attempt only gains the endpoint's acknowledgment, and only while it was settled after $1.
const sqlSettleAttempts = `
	WITH next AS (
		SELECT a.id,
		       CASE
		         WHEN a.status = 'settled' THEN 'settled'
		         WHEN q.status IN ('reserved', 'queued', 'revoking') THEN 'handed_over'
		         WHEN q.status IN ('transmitted', 'delivered', 'acked') OR q.result IN ('expired', 'invalid') THEN 'settled'
		         ELSE 'burned'
		       END AS status,
		       COALESCE(a.station_accepted_at, q.acknowledged_at) AS station_accepted_at,
		       CASE WHEN q.status IN ('transmitted', 'delivered', 'acked')
		            THEN COALESCE(a.radio_sent_at, q.transmitted_at) ELSE a.radio_sent_at END AS radio_sent_at,
		       COALESCE(a.endpoint_acknowledged_at, q.endpoint_acked_at) AS endpoint_acknowledged_at
		FROM downlink_transmissions a JOIN downlink_queue q ON q.id = a.downlink_id
		WHERE (a.status = 'handed_over'
		       OR (a.status = 'settled' AND a.endpoint_acknowledged_at IS NULL AND q.endpoint_acked_at IS NOT NULL AND a.updated_at > $1))
		  AND a.attempt = (SELECT MAX(m.attempt) FROM downlink_transmissions m WHERE m.downlink_id = a.downlink_id))
	UPDATE downlink_transmissions a
	SET status = n.status, station_accepted_at = n.station_accepted_at, radio_sent_at = n.radio_sent_at,
	    endpoint_acknowledged_at = n.endpoint_acknowledged_at, updated_at = NOW()
	FROM next n
	WHERE a.id = n.id
	  AND (a.status, a.station_accepted_at, a.radio_sent_at, a.endpoint_acknowledged_at)
	      IS DISTINCT FROM (n.status, n.station_accepted_at, n.radio_sent_at, n.endpoint_acknowledged_at)`

const sqlGiveUpDownlinkAttempt = `
	WITH ended AS (
		UPDATE downlink_transmissions SET status = 'burned', updated_at = NOW()
		WHERE tenant_id = $1 AND id = $2 AND status = $3 RETURNING downlink_id),
	freed AS (
		UPDATE downlink_queue q SET status = 'pending', bs_eui = NULL, updated_at = NOW()
		FROM ended WHERE q.id = ended.downlink_id AND q.status = 'reserved' RETURNING q.id)
	SELECT COUNT(*) FROM ended`

// DownlinkAttemptRepository keeps one row per attempt to hand a command to a base station.
type DownlinkAttemptRepository struct {
	db sqlx.ExtContext
}

// NewDownlinkAttemptRepository creates the repository.
func NewDownlinkAttemptRepository(db sqlx.ExtContext) *DownlinkAttemptRepository {
	return &DownlinkAttemptRepository{db: db}
}

// Insert stores a prepared attempt, giving it its number. A packet counter number another attempt already holds is
// refused by the database, so a number is never used twice.
func (r *DownlinkAttemptRepository) Insert(ctx context.Context, attempt *models.DownlinkAttempt) error {
	err := r.db.QueryRowxContext(ctx, sqlInsertDownlinkAttempt,
		attempt.TenantID, attempt.DownlinkID, attempt.EndpointID, attempt.SetupNumber, attempt.SessionNumber,
		attempt.Format, attempt.CryptoMode, nullableFingerprint(attempt.KeyFingerprint), attempt.CounterKind, attempt.Counter,
		attempt.SourceRevision, attempt.Payload, attempt.LatestHandoverAt,
	).Scan(&attempt.ID, &attempt.Attempt, &attempt.CreatedAt)
	if err != nil {
		return fmt.Errorf("%s: %w", errWrapInsertDownlinkAttempt, err)
	}
	attempt.Status = models.AttemptPrepared
	return nil
}

func nullableFingerprint(fingerprint models.KeyFingerprint) interface{} {
	if len(fingerprint) == 0 {
		return nil
	}
	return []byte(fingerprint)
}

// Latest returns the newest attempt of a command, or storage.ErrNotFound when it has none.
func (r *DownlinkAttemptRepository) Latest(ctx context.Context, tenantID, downlinkID int64) (*models.DownlinkAttempt, error) {
	attempt := &models.DownlinkAttempt{}
	err := sqlx.GetContext(ctx, r.db, attempt, sqlLatestDownlinkAttempt, tenantID, downlinkID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, storage.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %w", errWrapGetDownlinkAttempt, err)
	}
	return attempt, nil
}

// HandOver marks a prepared attempt as handed to the station named, if what it was prepared against still holds;
// it counts as handed over from before the write, so a write that fails or is unclear leaves it uncertain. False
// when the attempt was not prepared or the endpoint changed since.
func (r *DownlinkAttemptRepository) HandOver(ctx context.Context, tenantID, id int64, bsEUI []byte, stationSessionID int64) (bool, error) {
	result, err := r.db.ExecContext(ctx, sqlHandOverAttempt, tenantID, id, bsEUI, models.AttemptHandedOver, models.AttemptPrepared, stationSessionID)
	if err != nil {
		return false, fmt.Errorf("%s: %w", errWrapMoveDownlinkAttempt, err)
	}
	return changedRows(result)
}

// GiveUp ends an attempt that never reached a station, found in the state the caller saw, and returns its command
// to pending in the same statement. False when the attempt was no longer in that state, and then nothing is freed.
func (r *DownlinkAttemptRepository) GiveUp(ctx context.Context, tenantID, id int64, from models.AttemptStatus) (bool, error) {
	var ended int
	if err := sqlx.GetContext(ctx, r.db, &ended, sqlGiveUpDownlinkAttempt, tenantID, id, from); err != nil {
		return false, fmt.Errorf("%s: %w", errWrapMoveDownlinkAttempt, err)
	}
	return ended > 0, nil
}

// BurnStalePrepared burns every attempt prepared before the given time and returns its command to pending.
func (r *DownlinkAttemptRepository) BurnStalePrepared(ctx context.Context, before time.Time) (int64, error) {
	result, err := r.db.ExecContext(ctx, sqlBurnStalePrepared, before)
	if err != nil {
		return 0, fmt.Errorf("%s: %w", errWrapMoveDownlinkAttempt, err)
	}
	changed, err := result.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("%s: %w", errWrapMoveDownlinkAttempt, err)
	}
	return changed, nil
}

// SettleAttempts records the facts the station and the endpoint reported for handed-over attempts and ends the
// attempts that are known to be over; it returns how many attempts changed.
func (r *DownlinkAttemptRepository) SettleAttempts(ctx context.Context, lateAcknowledgmentsSince time.Time) (int64, error) {
	result, err := r.db.ExecContext(ctx, sqlSettleAttempts, lateAcknowledgmentsSince)
	if err != nil {
		return 0, fmt.Errorf("%s: %w", errWrapMoveDownlinkAttempt, err)
	}
	changed, err := result.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("%s: %w", errWrapMoveDownlinkAttempt, err)
	}
	return changed, nil
}

func changedRows(result sql.Result) (bool, error) {
	changed, err := result.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("%s: %w", errWrapMoveDownlinkAttempt, err)
	}
	return changed > 0, nil
}

// RecordOperation stores the station operation that carries the attempt.
func (r *DownlinkAttemptRepository) RecordOperation(ctx context.Context, tenantID, id, operationID int64) error {
	if _, err := r.db.ExecContext(ctx, sqlRecordAttemptOperation, tenantID, id, operationID); err != nil {
		return fmt.Errorf("%s: %w", errWrapRecordAttemptOperation, err)
	}
	return nil
}

// StandsOnResume tells whether the command of a stored dlDataQue may be written to the station again.
// A command that is gone, or whose endpoint is, does not.
func (r *DownlinkAttemptRepository) StandsOnResume(ctx context.Context, stored models.ResumedDownlink, now time.Time) (bool, error) {
	var stands bool
	err := sqlx.GetContext(ctx, r.db, &stands, sqlResumeStands, stored.TenantID, stored.OperationID, stored.BsEUI, now,
		stored.StationSessionID, models.AttemptHandedOver, stored.QueID)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("%s: %w", errWrapResumeStands, err)
	}
	return stands, nil
}
