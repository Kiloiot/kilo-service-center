package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"github.com/lib/pq"

	"github.com/Kiloiot/kilo-service-center/KC-DB/internal/sqlcleanup"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/mioty"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

const sqlAcknowledgeWindow = `
		WITH acknowledged AS (
			UPDATE downlink_queue
			SET endpoint_acked_at = $5, updated_at = $5
			WHERE id = (
				SELECT id FROM downlink_queue
				WHERE tenant_id = $1 AND ep_eui = $2 AND transmission_packet_cnt = $3
				  AND status = $4 AND endpoint_acked_at IS NULL AND transmitted_at >= $8
				ORDER BY transmitted_at DESC NULLS LAST, id DESC
				LIMIT 1
			) AND endpoint_acked_at IS NULL
			RETURNING ` + downlinkOutcomeColumns + `
		), queued AS (
			INSERT INTO message_delivery_outbox (message_id, channel, owner_tenant_id, acknowledged_downlink_id, next_attempt_at, created_at)
			SELECT $6, channel, $1, acknowledged.id, $5, $5
			FROM acknowledged CROSS JOIN unnest($7::message_delivery_channel[]) AS channel
		)
		SELECT ` + downlinkOutcomeColumns + ` FROM acknowledged`

const (
	sqlKeepAcknowledgment    = `UPDATE uplink_transmissions SET ack_channels = $2::message_delivery_channel[] WHERE id = $1`
	sqlWaitingAcknowledgment = `
		SELECT t.id, t.endpoint_id, t.reading_id, t.session_number, t.ack_channels FROM uplink_transmissions t
		JOIN endpoints e ON e.tenant_id = t.tenant_id AND e.id = t.endpoint_id
		WHERE t.tenant_id = $1 AND t.ep_eui = $2 AND t.packet_cnt = $3 + 1 AND t.ack_channels IS NOT NULL
		  AND t.status = 'settled' AND t.is_accepted AND t.setup_number = e.setup_number AND t.session_number = e.session_number
		ORDER BY t.id DESC
		LIMIT 1
		FOR UPDATE OF t`
	sqlLockEndpointOfAcknowledgment = `SELECT id FROM endpoints WHERE tenant_id = $1 AND ep_eui = $2 FOR UPDATE`
	sqlClearAcknowledgment          = `UPDATE uplink_transmissions SET ack_channels = NULL WHERE id = $1`
)

type windowAck struct {
	TenantID       int64
	EpEUI          []byte
	Window         int64
	At             time.Time
	ReadingID      uuid.UUID
	Channels       []models.DeliveryChannel
	SessionStarted time.Time
}

type rowQuerier interface {
	QueryRowxContext(ctx context.Context, query string, args ...interface{}) *sqlx.Row
}

// acknowledgeWindow marks the command transmitted in the window acknowledged and queues the acknowledgment; sql.ErrNoRows when no such command stands.
func acknowledgeWindow(ctx context.Context, q rowQuerier, ack windowAck) (*storage.DownlinkMessage, error) {
	row := q.QueryRowxContext(ctx, sqlAcknowledgeWindow, ack.TenantID, ack.EpEUI, ack.Window,
		mioty.DLQueueStatusTransmitted, ack.At, ack.ReadingID, deliveryChannelArray(ack.Channels), ack.SessionStarted)
	return scanDownlinkOutcome(row)
}

// keepAcknowledgment keeps an acknowledgment whose command has no result yet with the reading, until the result arrives.
func (s *UplinkTransmissionStore) keepAcknowledgment(ctx context.Context, tx *sqlx.Tx, transmissionID int64, channels []models.DeliveryChannel) error {
	if _, err := tx.ExecContext(ctx, sqlKeepAcknowledgment, transmissionID, deliveryChannelArray(channels)); err != nil {
		return fmt.Errorf("%s: %w", errWrapSettleKeepAcknowledgment, err)
	}
	return nil
}

// AcknowledgePending matches the acknowledgment a decided reading kept to the command whose result just arrived, in the
// window downlinkPacketCnt. The reading must be the accepted one of the endpoint's present setup and session; it is
// matched once, after the endpoint lock the decision holds, so a decision still open is waited for. The returned acknowledgment is nil when nothing waited for this command.
func (s *UplinkTransmissionStore) AcknowledgePending(ctx context.Context, tenantID int64, epEUI uint64, downlinkPacketCnt int64) (_ *models.DownlinkAcknowledged, err error) {
	tx, err := s.db.BeginTxx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", errWrapAcknowledgePending, err)
	}
	defer sqlcleanup.RollbackUncommitted(tx, errWrapRollbackTransaction, &err)
	var endpointID int64
	err = tx.GetContext(ctx, &endpointID, sqlLockEndpointOfAcknowledgment, tenantID, mioty.EUI64Bytes(epEUI))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %w", errWrapAcknowledgePending, err)
	}
	var waiting struct {
		ID        int64          `db:"id"`
		Endpoint  int64          `db:"endpoint_id"`
		ReadingID uuid.UUID      `db:"reading_id"`
		Session   int64          `db:"session_number"`
		Channels  pq.StringArray `db:"ack_channels"`
	}
	err = tx.GetContext(ctx, &waiting, sqlWaitingAcknowledgment, tenantID, mioty.EUI64Bytes(epEUI), downlinkPacketCnt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %w", errWrapAcknowledgePending, err)
	}
	channels := make([]models.DeliveryChannel, len(waiting.Channels))
	for i, channel := range waiting.Channels {
		channels[i] = models.DeliveryChannel(channel)
	}
	started := time.Time{}
	if waiting.Session > 0 {
		if err := tx.GetContext(ctx, &started, sqlSessionStartedAt, waiting.Endpoint); err != nil && !errors.Is(err, sql.ErrNoRows) {
			return nil, fmt.Errorf("%s: %w", errWrapAcknowledgePending, err)
		}
	}
	downlink, err := acknowledgeWindow(ctx, tx, windowAck{
		TenantID: tenantID, EpEUI: mioty.EUI64Bytes(epEUI), Window: downlinkPacketCnt, At: s.clock.Now(), ReadingID: waiting.ReadingID, Channels: channels, SessionStarted: started,
	})
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %w", errWrapAcknowledgePending, err)
	}
	if _, err := tx.ExecContext(ctx, sqlClearAcknowledgment, waiting.ID); err != nil {
		return nil, fmt.Errorf("%s: %w", errWrapAcknowledgePending, err)
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("%s: %w", errWrapAcknowledgePending, err)
	}
	return &models.DownlinkAcknowledged{DownlinkID: downlink.ID, QueID: downlink.QueID, Window: uint32(downlinkPacketCnt)}, nil //nolint:gosec // G115: stored from the 32-bit counter of a frame
}
