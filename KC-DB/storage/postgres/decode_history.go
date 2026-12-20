package postgres

import (
	"context"
	"fmt"

	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/mioty"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

// sqlDecodeHistoryFmt counts one table's uplinks of one owner.
const sqlDecodeHistoryFmt = `SELECT '%[1]s' AS source, org_uuid, COALESCE(decode_status, '') AS decode_status, format,
		blueprint_version_id IS NOT NULL AS has_version, COUNT(*) AS uplinks
	FROM %[1]s WHERE owner_tenant_id = $1 AND command_type = $2
	GROUP BY org_uuid, decode_status, format, blueprint_version_id IS NOT NULL`

var sqlDecodeHistory = fmt.Sprintf(sqlDecodeHistoryFmt, models.DecodeHistoryMessages) + " UNION ALL " +
	fmt.Sprintf(sqlDecodeHistoryFmt, models.DecodeHistoryArchive) +
	" ORDER BY source, decode_status, format NULLS FIRST, has_version, org_uuid"

// CountDecodeHistory counts the owner's stored uplinks by decoding outcome. One
// statement reads both tables, so an archiving run between them cannot skew it.
func (r *MessageRepository) CountDecodeHistory(ctx context.Context, tenantID int64) ([]models.DecodeHistoryCount, error) {
	var counts []models.DecodeHistoryCount
	if err := r.db.SelectContext(ctx, &counts, sqlDecodeHistory, tenantID, mioty.CmdULData); err != nil {
		return nil, fmt.Errorf("%s: %w", errWrapCountMessages, err)
	}
	return counts, nil
}
