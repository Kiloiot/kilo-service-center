package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/jmoiron/sqlx"
	"github.com/lib/pq"

	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

// sqlConfirmStationAttachment records a station's answer for exactly the decision the endpoint holds
// now: the stored values are the endpoint's own, read in the same statement that checks them against
// the ones the propagate carried. Whether the station is to hold the endpoint is not decided here: the
// row records what the station answered, the work function decides what it still lacks. It returns a row only when the confirmation is new
// or changed.
const sqlConfirmStationAttachment = `
	INSERT INTO station_attachments AS held
		(basestation_session_id, ep_eui, tenant_id, endpoint_id, decision, decided_at, setup_number, session_number, confirmed_at)
	SELECT $1, e.ep_eui, e.tenant_id, e.id, $4::varchar, e.attachment_changed_at, e.setup_number, e.session_number, $8
	FROM endpoints e
	WHERE e.tenant_id = $2 AND e.id = $3
	  AND e.attachment_changed_at IS NOT DISTINCT FROM $5::timestamptz
	  AND e.setup_number = $6 AND e.session_number = $7
	ON CONFLICT (basestation_session_id, ep_eui) DO UPDATE
	SET endpoint_id = EXCLUDED.endpoint_id, tenant_id = EXCLUDED.tenant_id, decision = EXCLUDED.decision, decided_at = EXCLUDED.decided_at,
	    setup_number = EXCLUDED.setup_number, session_number = EXCLUDED.session_number,
	    confirmed_at = EXCLUDED.confirmed_at
	WHERE (held.endpoint_id, held.decision, held.decided_at, held.setup_number, held.session_number)
	      IS DISTINCT FROM (EXCLUDED.endpoint_id, EXCLUDED.decision, EXCLUDED.decided_at, EXCLUDED.setup_number, EXCLUDED.session_number)
	RETURNING 1`

// ConfirmStationAttachment records the answer of a base station session to the propagate of one endpoint
// decision. It reports whether the answer is new: false when the endpoint's decision, setup or session
// moved on since the propagate was sent, or when the station had already confirmed exactly this.
func (r *EndPointRepository) ConfirmStationAttachment(ctx context.Context, c models.StationConfirmation) (bool, error) {
	rows, err := r.db.QueryxContext(ctx, sqlConfirmStationAttachment,
		c.BaseStationSessionID, c.TenantID, c.EndpointID, c.Decision, c.DecidedAt, c.SetupNumber, c.SessionNumber,
		r.clock.Now())
	if err != nil {
		return false, fmt.Errorf("%s: %w", errWrapConfirmStationAttachment, err)
	}
	recorded := rows.Next()
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return false, fmt.Errorf("%s: %w", errWrapConfirmStationAttachment, err)
	}
	return recorded, nil
}

// sqlStationMayHold notes an attach the station took although it no longer stands. A recorded decision of the
// station other than a detach is left alone: the work function compares it with the decision in force.
const sqlStationMayHold = `
	INSERT INTO station_attachments AS held
		(basestation_session_id, ep_eui, tenant_id, endpoint_id, decision, decided_at, setup_number, session_number, confirmed_at)
	SELECT $1, $2, $3, (SELECT e.id FROM endpoints e WHERE e.tenant_id = $3 AND e.id = $4), $5::varchar, $6, $7, $8, $9
	ON CONFLICT (basestation_session_id, ep_eui) DO UPDATE
	SET endpoint_id = EXCLUDED.endpoint_id, tenant_id = EXCLUDED.tenant_id, decision = EXCLUDED.decision,
	    decided_at = EXCLUDED.decided_at, setup_number = EXCLUDED.setup_number, session_number = EXCLUDED.session_number,
	    confirmed_at = EXCLUDED.confirmed_at
	WHERE held.decision = $10::varchar`

// RecordStationMayHold records that a base station session took an attach that no longer stands, as held,
// so that the work function detaches it. The endpoint is linked when it still exists.
func (r *EndPointRepository) RecordStationMayHold(ctx context.Context, held models.StationMayHold) error {
	_, err := r.db.ExecContext(ctx, sqlStationMayHold, held.BaseStationSessionID, held.EUI, held.TenantID, held.EndpointID,
		models.DecisionAttached, held.DecidedAt, held.SetupNumber, held.SessionNumber, r.clock.Now(), models.DecisionDetached)
	if err != nil {
		return fmt.Errorf("%s: %w", errWrapRecordStationMayHold, err)
	}
	return nil
}

const sqlStationAttachmentsOf = `
	SELECT basestation_session_id, ep_eui, tenant_id, endpoint_id, decision, decided_at, setup_number, session_number, confirmed_at
	FROM station_attachments
	WHERE basestation_session_id = $1 AND endpoint_id = ANY($2)`

// StationAttachmentsOf returns what the base station session confirmed for the endpoints.
func (r *EndPointRepository) StationAttachmentsOf(ctx context.Context, sessionID int64, endpointIDs []int64) ([]models.StationAttachment, error) {
	var held []models.StationAttachment
	if err := sqlx.SelectContext(ctx, r.db, &held, sqlStationAttachmentsOf, sessionID, pq.Array(endpointIDs)); err != nil {
		return nil, fmt.Errorf("%s: %w", errWrapStationAttachmentsOf, err)
	}
	return held, nil
}

const sqlStationStateKnown = `SELECT synchronized_at IS NOT NULL FROM basestation_sessions WHERE id = $1`

// StationStateKnown reports whether the service center knows what the base station session holds.
func (r *EndPointRepository) StationStateKnown(ctx context.Context, sessionID int64) (bool, error) {
	var known bool
	err := r.db.QueryRowxContext(ctx, sqlStationStateKnown, sessionID).Scan(&known)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("%s: %w", errWrapStationStateKnown, err)
	}
	return known, nil
}

const sqlMarkStationSynchronized = `UPDATE basestation_sessions SET synchronized_at = $2 WHERE id = $1 AND synchronized_at IS NULL`

// MarkStationSynchronized records that a synchronization went through every endpoint of a session of unknown state.
func (r *EndPointRepository) MarkStationSynchronized(ctx context.Context, sessionID int64) error {
	if _, err := r.db.ExecContext(ctx, sqlMarkStationSynchronized, sessionID, r.clock.Now()); err != nil {
		return fmt.Errorf("%s: %w", errWrapMarkStationSynchronized, err)
	}
	return nil
}

const sqlStationRemovedEndpoints = `
	SELECT a.ep_eui, a.tenant_id FROM station_attachments a
	WHERE a.basestation_session_id = $1 AND a.endpoint_id IS NULL AND a.decision = $2
	  AND NOT EXISTS (SELECT 1 FROM endpoints e WHERE e.ep_eui = a.ep_eui AND e.ep_status = $3)
	ORDER BY a.ep_eui`

// StationRemovedEndpoints lists the endpoints removed while the base station session still held them; an EUI
// registered again and attached is replaced by its own attach, one still waiting to attach is detached.
func (r *EndPointRepository) StationRemovedEndpoints(ctx context.Context, sessionID int64) ([]models.RemovedStationEndpoint, error) {
	var removed []models.RemovedStationEndpoint
	if err := sqlx.SelectContext(ctx, r.db, &removed, sqlStationRemovedEndpoints, sessionID, models.DecisionAttached, models.EndpointStatusAttached); err != nil {
		return nil, fmt.Errorf("%s: %w", errWrapStationRemovedEndpoints, err)
	}
	return removed, nil
}

const sqlForgetRemovedEndpoint = `
	DELETE FROM station_attachments a
	WHERE a.basestation_session_id = $1 AND a.ep_eui = $2 AND a.endpoint_id IS NULL
	  AND NOT EXISTS (SELECT 1 FROM endpoints e WHERE e.ep_eui = a.ep_eui AND e.ep_status = $3)`

// ForgetRemovedEndpoint drops the record of a removed endpoint once the station answered its detach.
func (r *EndPointRepository) ForgetRemovedEndpoint(ctx context.Context, sessionID int64, eui models.EUI) error {
	if _, err := r.db.ExecContext(ctx, sqlForgetRemovedEndpoint, sessionID, eui[:], models.EndpointStatusAttached); err != nil {
		return fmt.Errorf("%s: %w", errWrapForgetRemovedEndpoint, err)
	}
	return nil
}

// sqlStationCandidates selects a page of the endpoints a base station session may lack work for: every
// attached one, every one it confirmed, and, while its state is unknown, every detached one.
const sqlStationCandidates = `SELECT ` + endpointPropagationColumns + ` FROM endpoints
	WHERE endpoints.id > $2
	  AND (endpoints.ep_status = $4
	       OR ($3 AND endpoints.ep_status = $5)
	       OR EXISTS (SELECT 1 FROM station_attachments a WHERE a.basestation_session_id = $1 AND a.endpoint_id = endpoints.id))
	ORDER BY endpoints.id
	LIMIT $6`

// ListStationCandidates returns a page of the endpoints of every tenant a base station session may lack
// work for, in ascending id after afterID. stateUnknown adds the detached endpoints, which a session
// whose state is not known may still hold.
func (r *EndPointRepository) ListStationCandidates(ctx context.Context, sessionID int64, stateUnknown bool, afterID int64, limit int) (models.EndpointPage, error) {
	return r.listEndpoints(ctx, errWrapListStationCandidates, sqlStationCandidates, limit,
		sessionID, afterID, stateUnknown, models.EndpointStatusAttached, models.EndpointStatusDetached, limit)
}
