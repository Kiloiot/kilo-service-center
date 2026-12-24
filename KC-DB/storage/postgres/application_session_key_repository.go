package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/Kiloiot/kilo-service-center/KC-DB/storage"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
	"github.com/Kiloiot/kilo-service-center/pkg/keycrypto"
	"github.com/jmoiron/sqlx"
)

const sqlGetApplicationSessionKey = `
	SELECT app_key_check, attach_cnt, session_key
	FROM application_session_keys
	WHERE endpoint_id = $1 AND tenant_id = $2`

// sqlSaveApplicationSessionKey never moves a key chain back: the stored key is
// replaced, under its own tenant only, by a later session's key or by a chain
// from another application key.
const sqlSaveApplicationSessionKey = `
	INSERT INTO application_session_keys (endpoint_id, tenant_id, app_key_check, attach_cnt, session_key)
	VALUES ($1, $2, $3, $4, $5)
	ON CONFLICT (endpoint_id) DO UPDATE
	SET app_key_check = EXCLUDED.app_key_check,
	    attach_cnt = EXCLUDED.attach_cnt,
	    session_key = EXCLUDED.session_key,
	    updated_at = NOW()
	WHERE application_session_keys.tenant_id = EXCLUDED.tenant_id
	  AND (application_session_keys.app_key_check <> EXCLUDED.app_key_check
	   OR application_session_keys.attach_cnt < EXCLUDED.attach_cnt)`

// ApplicationSessionKeyRepository stores the forward secret application
// session key of each endpoint as a keycrypto envelope. The table postdates
// the envelope conversion (000143), so it is not a rekey surface.
type ApplicationSessionKeyRepository struct {
	db     sqlx.ExtContext
	cipher keycrypto.Cipher
}

// NewApplicationSessionKeyRepository creates the repository; the cipher seals
// the session key on write and opens it on read.
func NewApplicationSessionKeyRepository(db sqlx.ExtContext, cipher keycrypto.Cipher) *ApplicationSessionKeyRepository {
	return &ApplicationSessionKeyRepository{db: db, cipher: cipher}
}

// Get returns the endpoint's session key, or storage.ErrNotFound before its first forward secret session.
func (r *ApplicationSessionKeyRepository) Get(ctx context.Context, tenantID, endpointID int64) (*models.ApplicationSessionKey, error) {
	key := &models.ApplicationSessionKey{EndpointID: endpointID, TenantID: tenantID}
	var sealed []byte
	err := r.db.QueryRowxContext(ctx, sqlGetApplicationSessionKey, endpointID, tenantID).
		Scan(&key.AppKeyCheck, &key.AttachCnt, &sealed)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, storage.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %w", errWrapGetApplicationSessionKey, err)
	}
	if key.SessionKey, err = decryptKeyMaterial(r.cipher, sealed); err != nil {
		return nil, err
	}
	return key, nil
}

// Save records the endpoint's session key unless a later one is stored already.
func (r *ApplicationSessionKeyRepository) Save(ctx context.Context, key *models.ApplicationSessionKey) error {
	sealed, err := encryptKeyMaterial(r.cipher, key.SessionKey)
	if err != nil {
		return err
	}
	if _, err := r.db.ExecContext(ctx, sqlSaveApplicationSessionKey,
		key.EndpointID, key.TenantID, key.AppKeyCheck, key.AttachCnt, sealed); err != nil {
		return fmt.Errorf("%s: %w", errWrapSaveApplicationSessionKey, err)
	}
	return nil
}

// Delete drops the endpoint's key chain.
func (r *ApplicationSessionKeyRepository) Delete(ctx context.Context, tenantID, endpointID int64) error {
	if _, err := r.db.ExecContext(ctx, sqlDropKeyChain, tenantID, endpointID); err != nil {
		return fmt.Errorf("%s: %w", errWrapDropKeyChain, err)
	}
	return nil
}
