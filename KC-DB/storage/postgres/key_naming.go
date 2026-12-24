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

// KeyNaming names the counter of an application key the way the stored counters are named.
type KeyNaming struct {
	// Check gives the check value of a stored application key.
	Check func(appKey []byte) []byte
	// Fingerprint names a counter from a check value.
	Fingerprint CounterFingerprinter
}

// followed names the counter of the key the endpoint's chain follows: the stored key, or after its erasure the one
// the chain kept. storage.ErrNoKeyFingerprint when no naming is set or the endpoint has neither.
func (n KeyNaming) followed(ctx context.Context, q sqlx.QueryerContext, setup *models.EndpointSetup) (models.KeyFingerprint, error) {
	if n.Check == nil || n.Fingerprint == nil {
		return nil, storage.ErrNoKeyFingerprint
	}
	if len(setup.AppKey) > 0 {
		return models.KeyFingerprint(n.Fingerprint(n.Check(setup.AppKey), setup.EUI.ToUint64())), nil
	}
	var check []byte
	err := sqlx.GetContext(ctx, q, &check, sqlKeyChainCheck, setup.TenantID, setup.EndpointID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, storage.ErrNoKeyFingerprint
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %w", errWrapReadKeyChain, err)
	}
	return models.KeyFingerprint(n.Fingerprint(check, setup.EUI.ToUint64())), nil
}
