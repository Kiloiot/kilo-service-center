package postgres

import (
	"context"
	"fmt"

	"github.com/jmoiron/sqlx"

	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

const sqlProvenJoinStates = `
	SELECT j.id, j.status FROM pending_joins j
	WHERE j.id IN (SELECT DISTINCT proven_join_id FROM uplink_candidates WHERE tenant_id = $1 AND transmission_id = $2 AND proven_join_id IS NOT NULL)`

const sqlPinnedDefinitionOfTransmission = `SELECT definition_snapshot, calibration FROM uplink_transmissions WHERE id = $1`

// JoinCompletion completes the reserved join of an endpoint inside the decision's transaction, under the lock the
// decision already holds on the endpoint. definition is the definition pinned to the transmission, nil when none.
type JoinCompletion interface {
	CompleteReserved(ctx context.Context, tx *sqlx.Tx, tenantID, endpointID int64, definition *models.DefinitionSnapshot) (*models.CompletedJoin, error)
}

type provenJoin struct {
	ID     int64             `db:"id"`
	Status models.JoinStatus `db:"status"`
}

// loadProvenJoins reads where each join the copies of the transmission prove stands.
func loadProvenJoins(ctx context.Context, tx *sqlx.Tx, input *models.SettlementInput) error {
	var joins []provenJoin
	if err := tx.SelectContext(ctx, &joins, sqlProvenJoinStates, input.Transmission.TenantID, input.Transmission.ID); err != nil {
		return fmt.Errorf("%s: %w", errWrapSettleLoadJoins, err)
	}
	input.Joins = make(map[int64]models.JoinStatus, len(joins))
	for _, join := range joins {
		input.Joins[join.ID] = join.Status
	}
	return nil
}

// completeProvenJoin completes the join the accepted reading proves before the reading is stored, so the reading
// lands in the session the join opens.
func (s *UplinkTransmissionStore) completeProvenJoin(ctx context.Context, tx *sqlx.Tx, input *models.SettlementInput, settled *models.SettledTransmission) error {
	if settled.Plan.CompletesJoinID == 0 {
		return nil
	}
	if s.joins == nil {
		return errNoJoinCompletion
	}
	transmission := input.Transmission
	definition, err := s.pinnedDefinition(ctx, tx, transmission.ID)
	if err != nil {
		return fmt.Errorf("%s: %w", errWrapSettleCompleteJoin, err)
	}
	completed, err := s.joins.CompleteReserved(ctx, tx, transmission.TenantID, transmission.EndpointID, definition)
	if err != nil {
		return fmt.Errorf("%s: %w", errWrapSettleCompleteJoin, err)
	}
	if completed == nil {
		return fmt.Errorf("%s: %w", errWrapSettleCompleteJoin, errJoinNotReserved)
	}
	input.Endpoint.SessionNumber = transmission.SessionNumber
	settled.JoinCompleted = completed
	return nil
}

func (s *UplinkTransmissionStore) pinnedDefinition(ctx context.Context, tx *sqlx.Tx, transmissionID int64) (*models.DefinitionSnapshot, error) {
	var row struct {
		Definition  []byte `db:"definition_snapshot"`
		Calibration []byte `db:"calibration"`
	}
	if err := tx.GetContext(ctx, &row, sqlPinnedDefinitionOfTransmission, transmissionID); err != nil {
		return nil, err
	}
	return &models.DefinitionSnapshot{Blueprint: row.Definition, Calibration: row.Calibration}, nil
}
