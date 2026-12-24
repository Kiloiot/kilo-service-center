package postgres

import (
	"context"
	"fmt"

	"github.com/jmoiron/sqlx"

	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
	"github.com/Kiloiot/kilo-service-center/pkg/keycrypto"
)

// sqlHoldChangedSourceCommands holds the pending commands queued under another source; an endpoint on the
// previous rules holds nothing, its commands are sent as before.
const sqlHoldChangedSourceCommands = `
	UPDATE downlink_queue SET hold_reason = $5
	WHERE tenant_id = $1 AND ep_eui = (SELECT ep_eui FROM endpoints WHERE tenant_id = $1 AND id = $2 AND rules_status <> $6)
	  AND status = 'pending'
	  AND (source_type <> $3 OR source_revision IS DISTINCT FROM $4)`

// CommandSourceDecisions records who protects an endpoint's commands.
type CommandSourceDecisions struct {
	db     *sqlx.DB
	cipher keycrypto.Cipher
	naming KeyNaming
}

// NewCommandSourceDecisions creates the repository over the endpoint repository's key cipher.
func NewCommandSourceDecisions(db *sqlx.DB, endpoints *EndPointRepository) *CommandSourceDecisions {
	return &CommandSourceDecisions{db: db, cipher: endpoints.cipher}
}

// UseKeyNaming sets how the counter of an application key is named.
func (r *CommandSourceDecisions) UseKeyNaming(naming KeyNaming) {
	r.naming = naming
}

// Decide records the decision under the endpoint's lock, in one transaction: the source and its revision, the
// downlink counter, and the hold of the commands queued under the source before. An endpoint of another tenant
// is storage.ErrNotFound, one with neither a stored key nor a key chain storage.ErrNoKeyFingerprint, and a last number below the
// known one storage.ErrCounterBelowLast.
func (r *CommandSourceDecisions) Decide(ctx context.Context, decision models.CommandSourceDecision) (*models.CommandSource, error) {
	var recorded *models.CommandSource
	err := underEndpointLock(ctx, r.db, r.cipher, decision.TenantID, decision.EndpointID, func(tx *sqlx.Tx, setup *models.EndpointSetup) error {
		fingerprint, err := r.naming.followed(ctx, tx, setup)
		if err != nil {
			return err
		}
		source := &models.CommandSource{
			EndpointID: decision.EndpointID, TenantID: decision.TenantID, Type: decision.Type, ACEUI: decision.ACEUI,
			KeyFingerprint: fingerprint,
		}
		sources := NewCommandSourceRepository(tx)
		changed, err := sources.Set(ctx, source)
		if err != nil {
			return err
		}
		if !changed {
			if source, err = sources.Get(ctx, decision.TenantID, decision.EndpointID, source.KeyFingerprint); err != nil {
				return err
			}
		}
		if decision.LastUsedNumber != nil {
			if err = NewApplicationKeyCounterRepository(tx).Prove(ctx, source.KeyFingerprint, models.CounterDownlink, *decision.LastUsedNumber); err != nil {
				return err
			}
		}
		if changed {
			_, err = tx.ExecContext(ctx, sqlHoldChangedSourceCommands,
				decision.TenantID, decision.EndpointID, source.Type, source.Revision, models.HoldSourceChanged, models.RulesPrevious)
			if err != nil {
				return fmt.Errorf("%s: %w", errWrapHoldChangedSourceCommands, err)
			}
		}
		recorded = source
		return nil
	})
	return recorded, err
}
