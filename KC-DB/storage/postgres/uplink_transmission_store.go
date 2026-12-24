package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"

	"github.com/Kiloiot/kilo-service-center/KC-DB/internal/sqlcleanup"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/mioty"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
	"github.com/Kiloiot/kilo-service-center/pkg/clock"
	"github.com/Kiloiot/kilo-service-center/pkg/logger"
)

const (
	sqlLockTransmissionNumber = `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`
	sqlGetStationAnswer       = `
		SELECT station_session_id, op_id, tenant_id, reading_id, answered_at
		FROM station_operation_results WHERE station_session_id = $1 AND op_id = $2`
	sqlTransmissionsOfNumber = `
		SELECT id, reading_id, tenant_id, endpoint_id, ep_eui, setup_number, session_number, packet_cnt,
		       first_arrival_at, decide_at, org_uuid, status, settled_at, is_accepted
		FROM uplink_transmissions
		WHERE tenant_id = $1 AND endpoint_id = $2 AND setup_number = $3 AND session_number = $4 AND packet_cnt = $5
		  AND (status = 'open' OR (status = 'settled' AND settled_at > $6))
		ORDER BY first_arrival_at, id
		FOR NO KEY UPDATE`
	sqlCopiesOfTransmission = `
		SELECT id, transmission_id, content_hash, format, check_status, withheld_reason, is_winner, is_own_station,
		       station_session_id, bs_eui, rx_time, arrived_at
		FROM uplink_candidates WHERE tenant_id = $1 AND transmission_id = $2 ORDER BY arrived_at, id`
	sqlInsertTransmission = `
		INSERT INTO uplink_transmissions (reading_id, tenant_id, endpoint_id, setup_number, session_number, packet_cnt,
			first_arrival_at, decide_at, definition_snapshot, calibration, org_uuid, ep_eui)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)
		RETURNING id`
	sqlInsertCandidate = `
		INSERT INTO uplink_candidates (transmission_id, tenant_id, content_hash, format, user_data, check_status, withheld_reason,
			decode_status, decode_error_code, decoded_payload, decoded_payload_exact, application_counter, is_own_station,
			station_session_id, bs_eui, op_id, rx_time, rx_duration, snr, rssi, eq_snr, profile, mode, subpackets,
			is_dl_open, is_response_exp, is_dl_ack, arrived_at, application_key_check, dl_rx_snr, dl_rx_rssi, proven_join_id)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, $20, $21, $22, $23, $24,
			$25, $26, $27, $28, $29, $30, $31, $32)`
	sqlInsertStationAnswer = `
		INSERT INTO station_operation_results (station_session_id, op_id, tenant_id, reading_id, answered_at)
		VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (station_session_id, op_id) DO NOTHING`
	sqlReadingOfTransmission = `SELECT reading_id FROM uplink_transmissions WHERE id = $1`
)

// UplinkTransmissionStore keeps one record per radio transmission and the
// station answers; collection and decision each run in their own transaction.
type UplinkTransmissionStore struct {
	db      *sqlx.DB
	clock   clock.Clock
	log     logger.Logger
	matcher models.ArrivalMatcher
	hasher  func(format *uint8, userData []byte) []byte
	joins   JoinCompletion
	// fingerprint names the counter of an application key.
	fingerprint CounterFingerprinter
}

// UseJoinCompletion sets how a reading that proves a reserved join completes it; without it such a reading fails its decision.
func (s *UplinkTransmissionStore) UseJoinCompletion(joins JoinCompletion) { s.joins = joins }

// NewUplinkTransmissionStore creates the store; matcher applies the matching order to each copy.
func NewUplinkTransmissionStore(db *sqlx.DB, clk clock.Clock, log logger.Logger, matcher models.ArrivalMatcher) *UplinkTransmissionStore {
	return &UplinkTransmissionStore{db: db, clock: clk, log: log, matcher: matcher, hasher: models.ContentHash}
}

// Arrive stores one copy and the answer the station gets, in one transaction;
// the station may be told success once it returns. A copy that retries a
// station operation stores nothing and returns the stored answer.
func (s *UplinkTransmissionStore) Arrive(ctx context.Context, received *models.UplinkCopy, snapshot *models.DefinitionSnapshot) (_ *models.ArrivalResult, err error) {
	if err := validateUplinkCopy(received); err != nil {
		return nil, err
	}
	tx, err := s.db.BeginTxx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", errWrapArriveBegin, err)
	}
	defer sqlcleanup.RollbackUncommitted(tx, errWrapRollbackTransaction, &err)

	key := received.Key
	if _, err = tx.ExecContext(ctx, sqlLockTransmissionNumber,
		fmt.Sprintf("%d:%d:%d:%d:%d", key.TenantID, key.EndpointID, key.SetupNumber, key.SessionNumber, key.PacketCnt)); err != nil {
		return nil, fmt.Errorf("%s: %w", errWrapArriveLock, err)
	}
	now := s.clock.Now()
	matchContext, err := s.loadArrivalContext(ctx, tx, received, now)
	if err != nil {
		return nil, err
	}
	match := s.matcher.Match(matchContext)
	if recheck, err := s.recheckAgainstPinned(ctx, tx, match, snapshot); err != nil || recheck != nil {
		return recheck, err
	}
	result, err := s.apply(ctx, tx, received, snapshot, match, now)
	if err != nil {
		return nil, err
	}
	if match.Kind != models.ArrivalRetry && received.StationSessionID > 0 {
		if _, err = tx.ExecContext(ctx, sqlInsertStationAnswer, received.StationSessionID, received.Message.OpId, key.TenantID, result.ReadingID, now); err != nil {
			return nil, fmt.Errorf("%s: %w", errWrapArriveInsertAnswer, err)
		}
	}
	if err = tx.Commit(); err != nil {
		return nil, fmt.Errorf("%s: %w", errWrapArriveCommit, err)
	}
	return result, nil
}

func validateUplinkCopy(received *models.UplinkCopy) error {
	switch {
	case received == nil || received.Message == nil:
		return fmt.Errorf("%s: %w", errWrapArriveInvalidCopy, storage.ErrInvalidInput)
	case received.Key.TenantID <= 0 || received.Key.EndpointID <= 0:
		return fmt.Errorf("%s: %w", errWrapArriveInvalidCopy, storage.ErrInvalidTenantID)
	case received.StationSessionID < 0:
		return fmt.Errorf("%s: %w", errWrapArriveInvalidCopy, storage.ErrInvalidInput)
	}
	return nil
}

func (s *UplinkTransmissionStore) loadArrivalContext(ctx context.Context, tx *sqlx.Tx, received *models.UplinkCopy, now time.Time) (*models.ArrivalContext, error) {
	msg := received.Message
	arrival := &models.ArrivalContext{
		StationSessionID: received.StationSessionID,
		OpID:             msg.OpId,
		BsEUI:            mioty.EUI64Bytes(msg.BsEui),
		RxTime:           msg.RxTime,
		ContentHash:      s.hasher(msg.Format, msg.UserData),
		Format:           formatColumn(msg.Format),
		Now:              now,
	}
	if received.StationSessionID > 0 {
		var answer models.StationAnswer
		switch err := tx.GetContext(ctx, &answer, sqlGetStationAnswer, received.StationSessionID, msg.OpId); {
		case err == nil:
			arrival.Answer = &answer
		case !errors.Is(err, sql.ErrNoRows):
			return nil, fmt.Errorf("%s: %w", errWrapArriveLoadAnswer, err)
		}
	}
	key := received.Key
	var transmissions []models.Transmission
	if err := tx.SelectContext(ctx, &transmissions, sqlTransmissionsOfNumber,
		key.TenantID, key.EndpointID, key.SetupNumber, key.SessionNumber, int64(key.PacketCnt), now.Add(-mioty.LateReceptionWindow)); err != nil {
		return nil, fmt.Errorf("%s: %w", errWrapArriveLoadTransmissions, err)
	}
	for i := range transmissions {
		stored := models.StoredTransmission{Transmission: transmissions[i]}
		if err := tx.SelectContext(ctx, &stored.Copies, sqlCopiesOfTransmission, key.TenantID, stored.ID); err != nil {
			return nil, fmt.Errorf("%s: %w", errWrapArriveLoadCopies, err)
		}
		arrival.Transmissions = append(arrival.Transmissions, stored)
	}
	return arrival, nil
}

func formatColumn(format *uint8) *int16 {
	if format == nil {
		return nil
	}
	value := int16(*format)
	return &value
}

// apply stores the copy as the matching order decided.
func (s *UplinkTransmissionStore) apply(ctx context.Context, tx *sqlx.Tx, received *models.UplinkCopy, snapshot *models.DefinitionSnapshot,
	match models.ArrivalMatch, now time.Time,
) (*models.ArrivalResult, error) {
	switch match.Kind {
	case models.ArrivalRetry:
		return &models.ArrivalResult{Kind: match.Kind, ReadingID: match.ReadingID}, nil
	case models.ArrivalNew, models.ArrivalRepeat:
		transmission, err := s.insertTransmission(ctx, tx, received, snapshot, now)
		if err != nil {
			return nil, err
		}
		if err := s.insertCandidate(ctx, tx, transmission.ID, received, now); err != nil {
			return nil, err
		}
		return &models.ArrivalResult{Kind: match.Kind, ReadingID: transmission.ReadingID, TransmissionID: transmission.ID, DecideAt: transmission.DecideAt}, nil
	}
	joined := match.Transmission
	if err := s.insertCandidate(ctx, tx, joined.ID, received, now); err != nil {
		return nil, err
	}
	if match.Kind == models.ArrivalLate {
		if err := mergeLateReception(ctx, tx, joined, received); err != nil {
			return nil, err
		}
	}
	return &models.ArrivalResult{Kind: match.Kind, ReadingID: joined.ReadingID, TransmissionID: joined.ID, DecideAt: joined.DecideAt}, nil
}

func (s *UplinkTransmissionStore) insertTransmission(ctx context.Context, tx *sqlx.Tx, received *models.UplinkCopy,
	snapshot *models.DefinitionSnapshot, now time.Time,
) (*models.Transmission, error) {
	key := received.Key
	transmission := &models.Transmission{
		ReadingID: uuid.New(), TenantID: key.TenantID, EndpointID: key.EndpointID, SetupNumber: key.SetupNumber,
		SessionNumber: key.SessionNumber, PacketCnt: int64(key.PacketCnt), FirstArrivalAt: now,
		DecideAt: now.Add(mioty.TransmissionCollectionInterval), Status: models.TransmissionOpen,
	}
	definition, calibration := snapshot.Columns()
	if err := tx.GetContext(ctx, &transmission.ID, sqlInsertTransmission, transmission.ReadingID, key.TenantID, key.EndpointID,
		key.SetupNumber, key.SessionNumber, int64(key.PacketCnt), now, transmission.DecideAt, definition, calibration, received.OrgUUID,
		mioty.EUI64Bytes(received.Message.EpEui)); err != nil {
		return nil, fmt.Errorf("%s: %w", errWrapArriveInsertTransmission, err)
	}
	return transmission, nil
}

func (s *UplinkTransmissionStore) insertCandidate(ctx context.Context, tx *sqlx.Tx, transmissionID int64, received *models.UplinkCopy, now time.Time) error {
	msg := received.Message
	subpackets, err := jsonbText(msg.Subpackets != nil, msg.Subpackets, errWrapSerializeSubpackets)
	if err != nil {
		return err
	}
	var decoded *string
	if len(msg.DecodedPayload) > 0 {
		text := string(msg.DecodedPayload)
		decoded = &text
	}
	var exact *string
	if received.DecodedExact != "" {
		exact = &received.DecodedExact
	}
	var counter *int64
	if received.ApplicationCounter != nil {
		value := int64(*received.ApplicationCounter)
		counter = &value
	}
	var dlRxSnr, dlRxRssi *float64
	if len(msg.BaseStations) > 0 {
		dlRxSnr, dlRxRssi = msg.BaseStations[0].DlRxSnr, msg.BaseStations[0].DlRxRssi
	}
	var withheld *string
	if received.WithheldReason != "" {
		withheld = &received.WithheldReason
	}
	_, err = tx.ExecContext(ctx, sqlInsertCandidate, transmissionID, received.Key.TenantID, s.hasher(msg.Format, msg.UserData), formatColumn(msg.Format),
		msg.UserData, received.Check, withheld, nullableText(msg.DecodeStatus), nullableText(msg.DecodeErrorCode), decoded, exact, counter,
		received.IsOwnStation, nullableSession(received.StationSessionID), mioty.EUI64Bytes(msg.BsEui), msg.OpId, msg.RxTime, msg.RxDuration, msg.SNR, msg.RSSI,
		msg.EqSnr, msg.Profile, msg.Mode, subpackets, msg.DlOpen, msg.ResponseExp, msg.DlAck, now, received.ApplicationKeyCheck, dlRxSnr, dlRxRssi, received.ProvenJoinID)
	if err != nil {
		return fmt.Errorf("%s: %w", errWrapArriveInsertCandidate, err)
	}
	return nil
}

// nullableSession is NULL for a relayed reception, which has no station session of its own.
func nullableSession(id int64) *int64 {
	if id == 0 {
		return nil
	}
	return &id
}

func nullableText(text string) *string {
	if text == "" {
		return nil
	}
	return &text
}

// mergeLateReception adds the radio data of a late copy to the stored reading of its transmission.
func mergeLateReception(ctx context.Context, tx *sqlx.Tx, joined *models.StoredTransmission, received *models.UplinkCopy) error {
	var stored []byte
	err := tx.GetContext(ctx, &stored, sqlLockMessageReceptions, joined.ReadingID, joined.TenantID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("%s: %w", errWrapArriveMergeReception, err)
	}
	var receptions []mioty.BaseStationReception
	if len(stored) > 0 {
		if err := json.Unmarshal(stored, &receptions); err != nil {
			return fmt.Errorf("%s: %w", errWrapDeserializeBaseStations, err)
		}
	}
	msg := received.Message
	receptions = mergeReception(receptions, mioty.BaseStationReception{
		BsEui: msg.BsEui, RxTime: msg.RxTime, RxDuration: msg.RxDuration, Snr: msg.SNR, Rssi: msg.RSSI,
		EqSnr: msg.EqSnr, Profile: msg.Profile, Mode: msg.Mode, Subpackets: msg.Subpackets,
	})
	merged, err := json.Marshal(receptions)
	if err != nil {
		return fmt.Errorf("%s: %w", errWrapSerializeBaseStations, err)
	}
	mergedText := string(merged)
	if _, err := tx.ExecContext(ctx, sqlMergeMessageReceptions, joined.ReadingID, &mergedText); err != nil {
		return fmt.Errorf("%s: %w", errWrapUpdateBaseStations, err)
	}
	return nil
}

// PinnedDefinition returns the definition the oldest open transmission of the number was pinned to; nil when there is none.
func (s *UplinkTransmissionStore) PinnedDefinition(ctx context.Context, key models.TransmissionKey) (*models.DefinitionSnapshot, error) {
	var row struct {
		Definition  []byte `db:"definition_snapshot"`
		Calibration []byte `db:"calibration"`
	}
	err := s.db.GetContext(ctx, &row, `
		SELECT definition_snapshot, calibration FROM uplink_transmissions
		WHERE tenant_id = $1 AND endpoint_id = $2 AND setup_number = $3 AND session_number = $4 AND packet_cnt = $5 AND status = 'open'
		ORDER BY first_arrival_at, id LIMIT 1`, key.TenantID, key.EndpointID, key.SetupNumber, key.SessionNumber, int64(key.PacketCnt))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %w", errWrapArriveLoadTransmissions, err)
	}
	return &models.DefinitionSnapshot{Blueprint: row.Definition, Calibration: row.Calibration}, nil
}

// HasOpenReading reports whether a transmission of the endpoint still waits for its decision.
func (s *UplinkTransmissionStore) HasOpenReading(ctx context.Context, tenantID int64, eui []byte) (bool, error) {
	var open bool
	if err := s.db.GetContext(ctx, &open,
		`SELECT EXISTS (SELECT 1 FROM uplink_transmissions WHERE status = 'open' AND tenant_id = $1 AND ep_eui = $2)`, tenantID, eui); err != nil {
		return false, fmt.Errorf("%s: %w", errWrapHasOpenReading, err)
	}
	return open, nil
}

// HasOpenReadingOfEndpoint reports whether a transmission of the endpoint still waits for its decision.
func (s *UplinkTransmissionStore) HasOpenReadingOfEndpoint(ctx context.Context, tenantID, endpointID int64) (bool, error) {
	var open bool
	if err := s.db.GetContext(ctx, &open,
		`SELECT EXISTS (SELECT 1 FROM uplink_transmissions WHERE status = 'open' AND tenant_id = $1 AND endpoint_id = $2)`, tenantID, endpointID); err != nil {
		return false, fmt.Errorf("%s: %w", errWrapHasOpenReading, err)
	}
	return open, nil
}

// AnswerFor returns the reading a station was told about for an operation, storage.ErrNotFound for none.
func (s *UplinkTransmissionStore) AnswerFor(ctx context.Context, stationSessionID, opID int64) (*models.StationAnswer, error) {
	var answer models.StationAnswer
	err := s.db.GetContext(ctx, &answer, sqlGetStationAnswer, stationSessionID, opID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, storage.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %w", errWrapArriveLoadAnswer, err)
	}
	return &answer, nil
}

// DeleteAnswer removes the answer of a completed station operation.
func (s *UplinkTransmissionStore) DeleteAnswer(ctx context.Context, stationSessionID, opID int64) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM station_operation_results WHERE station_session_id = $1 AND op_id = $2`, stationSessionID, opID); err != nil {
		return fmt.Errorf("%s: %w", errWrapDeleteStationAnswer, err)
	}
	return nil
}
