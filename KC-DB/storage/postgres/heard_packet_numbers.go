package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/jmoiron/sqlx"

	"github.com/Kiloiot/kilo-service-center/KC-DB/storage"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

// sqlFirstHeard reads the classifier row of a packet number; an over-the-air attach and a new key delete those rows.
const sqlFirstHeard = `
	SELECT d.first_rx_time, COALESCE(m.packet_cnt_reused, false) AS is_repeat
	FROM endpoints e
	JOIN mioty_message_deduplication d ON d.owner_tenant_id = e.owner_tenant_id AND d.ep_eui = e.ep_eui AND d.packet_cnt = $3
	LEFT JOIN messages m ON m.id = d.first_message_id
	WHERE e.owner_tenant_id = $1 AND e.id = $2`

// HeardPacketNumbers reads which packet numbers an endpoint has used.
type HeardPacketNumbers struct {
	db sqlx.QueryerContext
}

// NewHeardPacketNumbers creates the reader.
func NewHeardPacketNumbers(db sqlx.QueryerContext) *HeardPacketNumbers {
	return &HeardPacketNumbers{db: db}
}

// FirstHeard returns the first reception of the number, or storage.ErrNotFound for one not heard yet.
func (r *HeardPacketNumbers) FirstHeard(ctx context.Context, ownerTenantID, endpointID int64, packetCnt uint32) (*models.HeardPacketNumber, error) {
	var first models.HeardPacketNumber
	err := sqlx.GetContext(ctx, r.db, &first, sqlFirstHeard, ownerTenantID, endpointID, int64(packetCnt))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, storage.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %w", errWrapReadHeardNumber, err)
	}
	return &first, nil
}
