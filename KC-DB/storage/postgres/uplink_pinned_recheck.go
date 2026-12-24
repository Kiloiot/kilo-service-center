package postgres

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/jmoiron/sqlx"

	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

const sqlPinnedDefinitionDiffers = `
	SELECT definition_snapshot IS DISTINCT FROM $2::jsonb OR calibration IS DISTINCT FROM $3::jsonb AS differs,
	       definition_snapshot::text AS blueprint, calibration::text AS calibration
	FROM uplink_transmissions WHERE id = $1`

// recheckAgainstPinned tells a copy of an open transmission that it was checked with another definition than the one the
// transmission is pinned to; nil when the copy stands.
func (s *UplinkTransmissionStore) recheckAgainstPinned(ctx context.Context, tx *sqlx.Tx, match models.ArrivalMatch, snapshot *models.DefinitionSnapshot) (*models.ArrivalResult, error) {
	if match.Kind != models.ArrivalJoined {
		return nil, nil
	}
	definition, calibration := snapshot.Columns()
	var pinned struct {
		Differs     bool           `db:"differs"`
		Blueprint   sql.NullString `db:"blueprint"`
		Calibration sql.NullString `db:"calibration"`
	}
	if err := tx.GetContext(ctx, &pinned, sqlPinnedDefinitionDiffers, match.Transmission.ID, definition, calibration); err != nil {
		return nil, fmt.Errorf("%s: %w", errWrapReadPinnedDefinition, err)
	}
	if !pinned.Differs {
		return nil, nil
	}
	result := &models.ArrivalResult{Kind: models.ArrivalRecheck, ReadingID: match.Transmission.ReadingID, TransmissionID: match.Transmission.ID}
	if pinned.Blueprint.Valid {
		result.Pinned = &models.DefinitionSnapshot{Blueprint: []byte(pinned.Blueprint.String), Calibration: []byte(pinned.Calibration.String)}
	}
	return result, nil
}
