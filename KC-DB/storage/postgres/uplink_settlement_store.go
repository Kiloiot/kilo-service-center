package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/jmoiron/sqlx"

	"github.com/Kiloiot/kilo-service-center/KC-DB/internal/sqlcleanup"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/mioty"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
	"github.com/Kiloiot/kilo-service-center/pkg/logger"
)

const (
	// sqlClaimDueTransmission keeps the readings of one endpoint in order, because its application counter only
	// goes up; a reading whose decision keeps failing holds the later ones up for $2 attempts.
	sqlClaimDueTransmission = `
		SELECT t.id, t.reading_id, t.tenant_id, COALESCE(t.endpoint_id, 0) AS endpoint_id, t.ep_eui, t.setup_number, t.session_number, t.packet_cnt,
		       t.first_arrival_at, t.decide_at, t.org_uuid, t.status, t.settled_at, t.is_accepted
		FROM uplink_transmissions t
		WHERE t.status = 'open' AND t.decide_at <= $1 AND (t.retry_at IS NULL OR t.retry_at <= $1)
		  AND NOT EXISTS (
		      SELECT 1 FROM uplink_transmissions earlier
		      WHERE earlier.tenant_id = t.tenant_id AND earlier.endpoint_id = t.endpoint_id AND earlier.status = 'open'
		        AND (earlier.decide_at, earlier.id) < (t.decide_at, t.id) AND earlier.attempt_count < $2)
		ORDER BY t.decide_at, t.id
		FOR UPDATE OF t SKIP LOCKED
		LIMIT 1`
	sqlLockSettlementEndpoint = `
		SELECT e.setup_number, e.session_number,
		       COALESCE(a.unprotected_policy, '') AS unprotected_policy
		FROM endpoints e LEFT JOIN endpoint_activations a ON a.endpoint_id = e.id
		WHERE e.tenant_id = $1 AND e.id = $2
		FOR UPDATE OF e`
	sqlCandidatesToDecide = `
		SELECT id, transmission_id, content_hash, format, check_status, withheld_reason, is_winner, is_own_station,
		       station_session_id, bs_eui, rx_time, arrived_at,
		       user_data, decode_status, decode_error_code, decoded_payload, decoded_payload_exact, application_counter,
		       application_key_check, op_id, rx_duration, snr, rssi, eq_snr, profile, mode, subpackets, dl_rx_snr, dl_rx_rssi,
		       is_dl_open, is_response_exp, is_dl_ack, proven_join_id
		FROM uplink_candidates WHERE tenant_id = $1 AND transmission_id = $2 ORDER BY arrived_at, id`
	sqlReadCounterStates = `
		SELECT tenant_id, endpoint_id, counter_kind, setup_number, session_number, key_check, history_status,
		       highest_counter, floor_counter, signature_checked_at, valid_signature_at, updated_at
		FROM packet_counter_states
		WHERE tenant_id = $1 AND endpoint_id = $2 AND setup_number = $3 AND counter_kind = 'network' AND session_number = $4`
	sqlReadUsedBlock = `
		SELECT bitmap FROM used_packet_counters
		WHERE tenant_id = $1 AND endpoint_id = $2 AND setup_number = $3 AND session_number = $4 AND block_index = $5`
	sqlWriteUsedBlock = `
		INSERT INTO used_packet_counters (tenant_id, endpoint_id, setup_number, session_number, block_index, bitmap)
		VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (tenant_id, endpoint_id, setup_number, session_number, block_index) DO UPDATE SET bitmap = EXCLUDED.bitmap`
	sqlWriteCounterState = `
		INSERT INTO packet_counter_states (tenant_id, endpoint_id, counter_kind, setup_number, session_number, key_check,
			history_status, highest_counter, floor_counter, signature_checked_at, valid_signature_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)
		ON CONFLICT (tenant_id, endpoint_id, counter_kind, setup_number, session_number, key_check) DO UPDATE
		SET history_status = EXCLUDED.history_status, highest_counter = EXCLUDED.highest_counter,
		    floor_counter = EXCLUDED.floor_counter, signature_checked_at = EXCLUDED.signature_checked_at,
		    valid_signature_at = EXCLUDED.valid_signature_at, updated_at = EXCLUDED.updated_at`
	sqlMarkCandidate        = `UPDATE uplink_candidates SET is_winner = $3, withheld_reason = COALESCE($4, withheld_reason) WHERE tenant_id = $1 AND id = $2`
	sqlMarkTransmission     = `UPDATE uplink_transmissions SET status = $2, settled_at = $3, is_accepted = $4 WHERE id = $1`
	sqlTouchEndpoint        = `UPDATE endpoints SET last_seen_at = NOW(), updated_at = NOW() WHERE tenant_id = $1 AND id = $2`
	sqlPostponeTransmission = `UPDATE uplink_transmissions SET attempt_count = attempt_count + 1,
		retry_at = $2::timestamptz + make_interval(secs => LEAST($3::float8 * power(2, LEAST(attempt_count, 20)), $4::float8)) WHERE id = $1 AND status = 'open'`
	sqlSessionStartedAt = `SELECT started_at FROM endpoint_sessions WHERE endpoint_id = $1 AND status = 'active' ORDER BY started_at DESC LIMIT 1`
)

// SettleNext decides the next transmission whose time has come, under the
// device lock and in one transaction: the reading, the counters, the device
// state, the delivery rows and the acknowledgement commit together or not at
// all. Several workers may call it; each takes another transmission. It
// returns nil when none is due. ackChannels are the channels an
// acknowledgement of a command is queued on.
func (s *UplinkTransmissionStore) SettleNext(ctx context.Context, settlement models.Settlement, ackChannels []models.DeliveryChannel) (_ *models.SettledTransmission, err error) {
	tx, err := s.db.BeginTxx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", errWrapSettleBegin, err)
	}
	now := s.clock.Now()
	var transmission models.Transmission
	defer func() {
		if err != nil && transmission.ID != 0 {
			err = fmt.Errorf(errFmtSettleTransmission+": %w", transmission.ID, err)
			s.postpone(ctx, transmission.ID, now)
		}
	}()
	defer sqlcleanup.RollbackUncommitted(tx, errWrapRollbackTransaction, &err)

	switch claimErr := tx.GetContext(ctx, &transmission, sqlClaimDueTransmission, now, mioty.TransmissionOrderAttempts); {
	case errors.Is(claimErr, sql.ErrNoRows):
		return nil, nil
	case claimErr != nil:
		return nil, fmt.Errorf("%s: %w", errWrapSettleClaim, claimErr)
	}
	input, err := s.loadSettlementInput(ctx, tx, transmission, now)
	if err != nil {
		return nil, err
	}
	plan, err := settlement.Decide(input)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", errWrapSettleDecide, err)
	}
	settled := &models.SettledTransmission{Transmission: transmission, Plan: *plan, ReadingID: transmission.ReadingID}
	if err = s.recordDecision(ctx, tx, input, settled, ackChannels, now); err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, fmt.Errorf("%s: %w", errWrapSettleCommit, err)
	}
	return settled, nil
}

// postpone leaves a transmission that cannot be decided for a growing time, so the others go on; it is never dropped and decide_at stays.
func (s *UplinkTransmissionStore) postpone(ctx context.Context, id int64, now time.Time) {
	if _, err := s.db.ExecContext(ctx, sqlPostponeTransmission, id, now,
		mioty.TransmissionRetryBase.Seconds(), mioty.TransmissionRetryCeiling.Seconds()); err != nil {
		s.log.ErrorContext(ctx, errWrapSettlePostpone, logger.FieldError, err)
	}
}

func (s *UplinkTransmissionStore) loadSettlementInput(ctx context.Context, tx *sqlx.Tx, transmission models.Transmission, now time.Time) (*models.SettlementInput, error) {
	input := &models.SettlementInput{Transmission: transmission, Now: now}
	if err := tx.SelectContext(ctx, &input.Candidates, sqlCandidatesToDecide, transmission.TenantID, transmission.ID); err != nil {
		return nil, fmt.Errorf("%s: %w", errWrapSettleLoadCandidates, err)
	}
	if transmission.EndpointRemoved() {
		return input, nil
	}
	if err := tx.GetContext(ctx, &input.Endpoint, sqlLockSettlementEndpoint, transmission.TenantID, transmission.EndpointID); err != nil {
		return nil, fmt.Errorf("%s: %w", errWrapSettleLockEndpoint, err)
	}
	if err := loadProvenJoins(ctx, tx, input); err != nil {
		return nil, err
	}
	var states []models.CounterState
	if err := tx.SelectContext(ctx, &states, sqlReadCounterStates,
		transmission.TenantID, transmission.EndpointID, transmission.SetupNumber, transmission.SessionNumber); err != nil {
		return nil, fmt.Errorf("%s: %w", errWrapReadCounterState, err)
	}
	input.Network = models.CounterState{
		TenantID: transmission.TenantID, EndpointID: transmission.EndpointID, Kind: models.PacketCounterNetwork,
		SetupNumber: transmission.SetupNumber, SessionNumber: transmission.SessionNumber, History: models.CounterHistoryEmpty,
	}
	for _, state := range states {
		input.Network = state
	}
	if err := s.loadApplicationCounters(ctx, tx, input); err != nil {
		return nil, err
	}
	block := transmission.PacketCnt / models.CounterBlockBits
	var bitmap []byte
	switch err := tx.GetContext(ctx, &bitmap, sqlReadUsedBlock, transmission.TenantID, transmission.EndpointID,
		transmission.SetupNumber, transmission.SessionNumber, block); {
	case err == nil:
		input.NetworkUsed = map[int64][]byte{block: bitmap}
	case !errors.Is(err, sql.ErrNoRows):
		return nil, fmt.Errorf("%s: %w", errWrapReadUsedCounters, err)
	}
	return input, nil
}

// recordDecision writes everything one decision changes.
func (s *UplinkTransmissionStore) recordDecision(ctx context.Context, tx *sqlx.Tx, input *models.SettlementInput,
	settled *models.SettledTransmission, ackChannels []models.DeliveryChannel, now time.Time,
) error {
	plan := &settled.Plan
	transmission := input.Transmission
	for id, reason := range plan.Withheld {
		if _, err := tx.ExecContext(ctx, sqlMarkCandidate, transmission.TenantID, id, false, reason); err != nil {
			return fmt.Errorf("%s: %w", errWrapSettleMarkCandidates, err)
		}
	}
	if plan.WinnerID != 0 {
		if _, err := tx.ExecContext(ctx, sqlMarkCandidate, transmission.TenantID, plan.WinnerID, true, nullableText(plan.Reason)); err != nil {
			return fmt.Errorf("%s: %w", errWrapSettleMarkCandidates, err)
		}
		if err := s.completeProvenJoin(ctx, tx, input, settled); err != nil {
			return err
		}
		if err := s.storeReading(ctx, tx, input, settled, now); err != nil {
			return err
		}
	}
	if err := s.recordCounters(ctx, tx, input, plan, now); err != nil {
		return err
	}
	if plan.WinnerID != 0 && plan.Acknowledges {
		if err := s.acknowledge(ctx, tx, input, settled, ackChannels, now); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, sqlMarkTransmission, transmission.ID, plan.Status, now, len(plan.Uses) > 0); err != nil {
		return fmt.Errorf("%s: %w", errWrapSettleMarkTransmission, err)
	}
	settled.Transmission.Status = plan.Status
	settled.Transmission.SettledAt = &now
	return nil
}

// storeReading writes the reading of the winning copy with the receptions of every copy of its content.
func (s *UplinkTransmissionStore) storeReading(ctx context.Context, tx *sqlx.Tx, input *models.SettlementInput,
	settled *models.SettledTransmission, now time.Time,
) error {
	plan := &settled.Plan
	winner := winningCandidate(input.Candidates, plan.WinnerID)
	msg := readingMessage(input, winner, plan)
	if err := insertULDataMessage(ctx, tx, s.log, msg, now); err != nil {
		return fmt.Errorf("%s: %w", errWrapSettleStoreReading, err)
	}
	if err := s.updateDevice(ctx, tx, input, plan, msg); err != nil {
		return fmt.Errorf("%s: %w", errWrapSettleStoreReading, err)
	}
	if err := insertDeliveryRows(ctx, tx, msg.ID, msg.TenantID, plan.Channels, now, now); err != nil {
		return fmt.Errorf("%s: %w", errWrapSettleStoreReading, err)
	}
	if plan.ValidSignature && plan.HasValues {
		if _, err := tx.ExecContext(ctx, sqlMarkFirstReading, msg.TenantID, input.Transmission.EndpointID, input.Transmission.SessionNumber, now); err != nil {
			return fmt.Errorf("%s: %w", errWrapMarkFirstReading, err)
		}
	}
	settled.Message = msg
	if winner.StationSessionID != nil {
		settled.StationSessionID = *winner.StationSessionID
	}
	return nil
}

// updateDevice moves the counters and the last reading of the device only for an accepted reading of its current setup and
// session; every other reading is at most a sign of life.
func (s *UplinkTransmissionStore) updateDevice(ctx context.Context, tx *sqlx.Tx, input *models.SettlementInput, plan *models.SettlementPlan, msg *mioty.ULDataMessage) error {
	transmission := input.Transmission
	current := input.Endpoint.SetupNumber == transmission.SetupNumber && input.Endpoint.SessionNumber == transmission.SessionNumber
	if len(plan.Uses) > 0 && current {
		return updateEndpointFromULData(ctx, tx, msg)
	}
	if _, err := tx.ExecContext(ctx, sqlTouchEndpoint, transmission.TenantID, transmission.EndpointID); err != nil {
		return fmt.Errorf("%s: %w", errWrapUpdateEndpointFromULData, err)
	}
	return nil
}

func winningCandidate(candidates []models.Candidate, id int64) *models.Candidate {
	for i := range candidates {
		if candidates[i].ID == id {
			return &candidates[i]
		}
	}
	return nil
}

// readingMessage builds the reading: the winner's content, the first arrival as its time, every reception of the same content.
func readingMessage(input *models.SettlementInput, winner *models.Candidate, plan *models.SettlementPlan) *mioty.ULDataMessage {
	transmission := input.Transmission
	notDuplicate := false
	session := transmission.SessionNumber
	packetCnt := uint32(transmission.PacketCnt) //nolint:gosec // G115: stored from the 32-bit counter of the frame
	msg := &mioty.ULDataMessage{
		ID: transmission.ReadingID.String(), CommandType: mioty.CmdULData, OpId: winner.OpID,
		EpEui: mioty.EUI64FromBytes(transmission.EpEUI[:]), BsEui: mioty.EUI64FromBytes(winner.BsEUI), TenantID: transmission.TenantID,
		RxTime: winner.RxTime, PacketCnt: packetCnt, SNR: winner.SNR, RSSI: winner.RSSI, UserData: winner.UserData,
		DlOpen: winner.IsDlOpen, ResponseExp: winner.IsResponseExp, DlAck: winner.IsDlAck, RxDuration: winner.RxDuration,
		EqSnr: winner.EqSNR, Profile: winner.Profile, Mode: winner.Mode, ReceivedAt: transmission.FirstArrivalAt,
		Duplicate: &notDuplicate, PacketCntReused: plan.NumberReused, SessionNumber: &session,
	}
	if transmission.OrgUUID != nil {
		org := transmission.OrgUUID.String()
		msg.OrgUUID = &org
	}
	if winner.Format != nil {
		format := uint8(*winner.Format) //nolint:gosec // G115: stored from the 8-bit format of the frame
		msg.Format = &format
	}
	msg.Subpackets = winner.Reception().Subpackets
	for i := range input.Candidates {
		if input.Candidates[i].SameContent(winner) {
			msg.BaseStations = mergeReception(msg.BaseStations, input.Candidates[i].Reception())
		}
	}
	if plan.HasValues {
		msg.DecodeStatus = valueOrEmpty(winner.DecodeStatus)
		msg.DecodeErrorCode = valueOrEmpty(winner.DecodeErrorCode)
		msg.DecodedPayload = winner.DecodedPayload
		msg.DecodedPayloadExact = valueOrEmpty(winner.DecodedExact)
		return msg
	}
	if plan.WithholdsData {
		msg.UserData = []byte{}
	}
	msg.DecodeStatus = mioty.DecodeStatusFailed
	msg.DecodeErrorCode = plan.Reason
	return msg
}

func valueOrEmpty(text *string) string {
	if text == nil {
		return ""
	}
	return *text
}

// recordCounters writes the counter state and the used numbers the decision changes.
func (s *UplinkTransmissionStore) recordCounters(ctx context.Context, tx *sqlx.Tx, input *models.SettlementInput, plan *models.SettlementPlan, now time.Time) error {
	transmission := input.Transmission
	if transmission.EndpointRemoved() {
		return nil
	}
	network := input.Network
	network.UpdatedAt = now
	if plan.SignatureChecked {
		network.SignatureCheckedAt = &now
	}
	if plan.ValidSignature {
		network.ValidSignatureAt = &now
	}
	states := []models.CounterState{network}
	for _, use := range plan.Uses {
		if use.Kind == models.PacketCounterNetwork {
			if err := s.useNetworkNumber(ctx, tx, input, &states[0], use.Counter); err != nil {
				return err
			}
			continue
		}
		if err := s.raiseApplicationCounter(ctx, tx, input, use); err != nil {
			return err
		}
	}
	for _, state := range states {
		if _, err := tx.ExecContext(ctx, sqlWriteCounterState, transmission.TenantID, transmission.EndpointID, state.Kind,
			transmission.SetupNumber, transmission.SessionNumber, nonNilKeyCheck(state.KeyCheck), state.History, state.Highest,
			state.Floor, state.SignatureCheckedAt, state.ValidSignatureAt, now); err != nil {
			return fmt.Errorf("%s: %w", errWrapWriteCounterState, err)
		}
	}
	return nil
}

func nonNilKeyCheck(keyCheck []byte) []byte {
	if keyCheck == nil {
		return []byte{}
	}
	return keyCheck
}

const bitsPerByte = 8

// useNetworkNumber sets the number's bit in its block and raises the highest.
func (s *UplinkTransmissionStore) useNetworkNumber(ctx context.Context, tx *sqlx.Tx, input *models.SettlementInput, state *models.CounterState, number uint32) error {
	transmission := input.Transmission
	block := int64(number) / models.CounterBlockBits
	bitmap := append([]byte(nil), input.NetworkUsed[block]...)
	if len(bitmap) == 0 {
		bitmap = make([]byte, models.CounterBlockBits/bitsPerByte)
	}
	bit := int64(number) % models.CounterBlockBits
	bitmap[bit/bitsPerByte] |= 1 << (bit % bitsPerByte)
	if _, err := tx.ExecContext(ctx, sqlWriteUsedBlock, transmission.TenantID, transmission.EndpointID,
		transmission.SetupNumber, transmission.SessionNumber, block, bitmap); err != nil {
		return fmt.Errorf("%s: %w", errWrapWriteUsedCounters, err)
	}
	if state.Highest == nil || *state.Highest < int64(number) {
		highest := int64(number)
		state.Highest = &highest
	}
	if state.History != models.CounterHistoryKnown {
		state.History = models.CounterHistoryKnown
	}
	return nil
}

// acknowledge marks the command of the window before the reading, sent since the session began, acknowledged.
func (s *UplinkTransmissionStore) acknowledge(ctx context.Context, tx *sqlx.Tx, input *models.SettlementInput,
	settled *models.SettledTransmission, channels []models.DeliveryChannel, now time.Time,
) error {
	transmission := input.Transmission
	if transmission.PacketCnt == 0 {
		return nil
	}
	window := transmission.PacketCnt - 1
	started := time.Time{}
	if input.Endpoint.SessionNumber > 0 {
		if err := tx.GetContext(ctx, &started, sqlSessionStartedAt, transmission.EndpointID); err != nil && !errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("%s: %w", errWrapSettleAcknowledge, err)
		}
	}
	downlink, err := acknowledgeWindow(ctx, tx, windowAck{
		TenantID: transmission.TenantID, EpEUI: transmission.EpEUI[:], Window: window, At: now, ReadingID: transmission.ReadingID, Channels: channels, SessionStarted: started,
	})
	if errors.Is(err, sql.ErrNoRows) {
		return s.keepAcknowledgment(ctx, tx, transmission.ID, channels)
	}
	if err != nil {
		return fmt.Errorf("%s: %w", errWrapSettleAcknowledge, err)
	}
	settled.Acknowledged = &models.DownlinkAcknowledged{DownlinkID: downlink.ID, QueID: downlink.QueID, Window: uint32(window)} //nolint:gosec // G115: stored from the 32-bit counter of a frame
	return nil
}
