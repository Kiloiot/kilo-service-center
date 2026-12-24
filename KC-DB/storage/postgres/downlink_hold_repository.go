package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/Kiloiot/kilo-service-center/KC-DB/storage"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
	"github.com/jmoiron/sqlx"
)

const sqlGetEndpointRulesByEUI = `SELECT rules_status FROM endpoints WHERE tenant_id = $1 AND ep_eui = $2`

// sqlHoldPendingDownlinks names the reason on every pending command that does not carry it yet.
const sqlHoldPendingDownlinks = `
	UPDATE downlink_queue SET hold_reason = $3
	WHERE tenant_id = $1 AND ep_eui = $2 AND status = 'pending' AND hold_reason IS DISTINCT FROM $3`

// sqlReleaseHeldDownlinks lifts one reason from the pending commands.
const sqlReleaseHeldDownlinks = `
	UPDATE downlink_queue SET hold_reason = NULL
	WHERE tenant_id = $1 AND ep_eui = $2 AND status = 'pending' AND hold_reason = $3`

// DownlinkHolds keeps the visible reason a pending command waits for.
type DownlinkHolds struct {
	db sqlx.ExtContext
}

// NewDownlinkHolds creates the repository.
func NewDownlinkHolds(db sqlx.ExtContext) *DownlinkHolds { return &DownlinkHolds{db: db} }

// RulesStatus returns the rules the endpoint follows, or storage.ErrNotFound for an unknown endpoint.
func (h *DownlinkHolds) RulesStatus(ctx context.Context, tenantID int64, epEUI []byte) (models.RulesStatus, error) {
	var status models.RulesStatus
	err := h.db.QueryRowxContext(ctx, sqlGetEndpointRulesByEUI, tenantID, epEUI).Scan(&status)
	if errors.Is(err, sql.ErrNoRows) {
		return "", storage.ErrNotFound
	}
	if err != nil {
		return "", fmt.Errorf("%s: %w", errWrapGetEndpointRulesByEUI, err)
	}
	return status, nil
}

// Hold marks the endpoint's pending commands as waiting for a reason.
func (h *DownlinkHolds) Hold(ctx context.Context, tenantID int64, epEUI []byte, reason models.HoldReason) error {
	if _, err := h.db.ExecContext(ctx, sqlHoldPendingDownlinks, tenantID, epEUI, reason); err != nil {
		return fmt.Errorf("%s: %w", errWrapHoldPendingDownlinks, err)
	}
	return nil
}

// Release lifts a reason from the endpoint's pending commands.
func (h *DownlinkHolds) Release(ctx context.Context, tenantID int64, epEUI []byte, reason models.HoldReason) error {
	if _, err := h.db.ExecContext(ctx, sqlReleaseHeldDownlinks, tenantID, epEUI, reason); err != nil {
		return fmt.Errorf("%s: %w", errWrapReleaseHeldDownlinks, err)
	}
	return nil
}
