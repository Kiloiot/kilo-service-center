package postgres

import (
	"context"
	"fmt"

	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

const (
	sqlOpenKeptAcknowledgments = `
		SELECT t.tenant_id, t.ep_eui, t.packet_cnt - 1 AS window FROM uplink_transmissions t
		JOIN endpoints e ON e.tenant_id = t.tenant_id AND e.id = t.endpoint_id
		WHERE t.ack_channels IS NOT NULL AND t.status = 'settled' AND t.is_accepted
		  AND t.setup_number = e.setup_number AND t.session_number = e.session_number
		  AND EXISTS (SELECT 1 FROM downlink_queue q
		              WHERE q.tenant_id = t.tenant_id AND q.ep_eui = t.ep_eui AND q.transmission_packet_cnt = t.packet_cnt - 1
		                AND q.status = 'transmitted' AND q.endpoint_acked_at IS NULL
		                AND (t.session_number = 0 OR q.transmitted_at >= COALESCE(
		                    (SELECT MAX(s.started_at) FROM endpoint_sessions s WHERE s.endpoint_id = t.endpoint_id AND s.status = 'active'), '-infinity')))
		ORDER BY t.id
		LIMIT $1`
	sqlEndKeptAcknowledgments = `
		UPDATE uplink_transmissions t SET ack_channels = NULL
		WHERE t.ack_channels IS NOT NULL
		  AND (t.settled_at < $1 OR t.endpoint_id IS NULL OR NOT EXISTS (
		        SELECT 1 FROM endpoints e WHERE e.tenant_id = t.tenant_id AND e.id = t.endpoint_id
		          AND e.setup_number = t.setup_number AND e.session_number = t.session_number))`
)

// MatchKeptAcknowledgments matches the kept acknowledgments whose command has been transmitted since, through the same
// transaction the arrival of a result uses, and ends the ones that can never match: those older than the retention,
// of a removed endpoint, or of a session or setup the endpoint has left. It returns how many it matched, at most limit.
func (s *UplinkTransmissionStore) MatchKeptAcknowledgments(ctx context.Context, limit int) (int, error) {
	var open []struct {
		TenantID int64      `db:"tenant_id"`
		EpEUI    models.EUI `db:"ep_eui"`
		Window   int64      `db:"window"`
	}
	if err := s.db.SelectContext(ctx, &open, sqlOpenKeptAcknowledgments, limit); err != nil {
		return 0, fmt.Errorf("%s: %w", errWrapListKeptAcknowledgments, err)
	}
	matched := 0
	for _, kept := range open {
		acknowledged, err := s.AcknowledgePending(ctx, kept.TenantID, kept.EpEUI.ToUint64(), kept.Window)
		if err != nil {
			return matched, err
		}
		if acknowledged != nil {
			matched++
		}
	}
	if _, err := s.db.ExecContext(ctx, sqlEndKeptAcknowledgments, s.clock.Now().Add(-models.KeptAcknowledgmentRetention)); err != nil {
		return matched, fmt.Errorf("%s: %w", errWrapEndKeptAcknowledgments, err)
	}
	return matched, nil
}
