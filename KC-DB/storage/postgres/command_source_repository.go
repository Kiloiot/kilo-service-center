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

const sqlGetCommandSource = `
	SELECT endpoint_id, tenant_id, key_fingerprint, source_type, ac_eui, revision
	FROM command_sources WHERE tenant_id = $1 AND endpoint_id = $2 AND key_fingerprint = $3`

// sqlSetCommandSource raises the revision only when the source differs, so repeating a decision changes nothing.
const sqlSetCommandSource = `
	INSERT INTO command_sources (endpoint_id, tenant_id, key_fingerprint, source_type, ac_eui, revision)
	VALUES ($1, $2, $3, $4, $5, 1)
	ON CONFLICT (endpoint_id, key_fingerprint) DO UPDATE
	SET source_type = EXCLUDED.source_type,
	    ac_eui = EXCLUDED.ac_eui,
	    revision = command_sources.revision + 1,
	    updated_at = NOW()
	WHERE command_sources.tenant_id = EXCLUDED.tenant_id
	  AND (command_sources.source_type <> EXCLUDED.source_type
	   OR command_sources.ac_eui IS DISTINCT FROM EXCLUDED.ac_eui)
	RETURNING revision`

// CommandSourceRepository records who protects the commands of an endpoint.
type CommandSourceRepository struct {
	db sqlx.ExtContext
}

// NewCommandSourceRepository creates the repository.
func NewCommandSourceRepository(db sqlx.ExtContext) *CommandSourceRepository {
	return &CommandSourceRepository{db: db}
}

// Get returns the source under a key, or storage.ErrNotFound when none was recorded.
func (r *CommandSourceRepository) Get(
	ctx context.Context, tenantID, endpointID int64, fingerprint models.KeyFingerprint,
) (*models.CommandSource, error) {
	source := &models.CommandSource{}
	err := r.db.QueryRowxContext(ctx, sqlGetCommandSource, tenantID, endpointID, []byte(fingerprint)).StructScan(source)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, storage.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %w", errWrapGetCommandSource, err)
	}
	return source, nil
}

// Set records the source and returns whether it changed, which also holds for the first record. A changed
// source may have used counter numbers the service center does not know, so the key's downlink counter is
// marked unproven in the same step; call it inside the transaction that saves the key.
func (r *CommandSourceRepository) Set(ctx context.Context, source *models.CommandSource) (bool, error) {
	var revision int64
	err := r.db.QueryRowxContext(ctx, sqlSetCommandSource,
		source.EndpointID, source.TenantID, []byte(source.KeyFingerprint), source.Type, source.ACEUI).Scan(&revision)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("%s: %w", errWrapSetCommandSource, err)
	}
	source.Revision = revision
	if revision == 1 && source.Type == models.SourceKiloCenter {
		return true, nil
	}
	return true, NewApplicationKeyCounterRepository(r.db).MarkUnproven(ctx, source.KeyFingerprint, models.CounterDownlink)
}
