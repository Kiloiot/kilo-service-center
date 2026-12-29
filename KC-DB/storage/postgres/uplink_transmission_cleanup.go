package postgres

import (
	"context"
	"fmt"

	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

const sqlDeleteDecidedTransmissions = `
	DELETE FROM uplink_transmissions WHERE id IN (
		SELECT id FROM uplink_transmissions WHERE status IN ('settled', 'unresolved') AND settled_at < $1 ORDER BY id LIMIT $2)`

// DeleteDecided removes up to DecidedCleanupBatch transmissions decided longer ago than the retention, with the
// copies that lost; an open transmission is never removed. It returns how many it removed.
func (s *UplinkTransmissionStore) DeleteDecided(ctx context.Context) (int64, error) {
	result, err := s.db.ExecContext(ctx, sqlDeleteDecidedTransmissions, s.clock.Now().Add(-models.DecidedTransmissionRetention), models.DecidedCleanupBatch)
	if err != nil {
		return 0, fmt.Errorf("%s: %w", errWrapCleanupTransmissions, err)
	}
	return result.RowsAffected()
}
