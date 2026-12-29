package postgres

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/jmoiron/sqlx"

	"github.com/Kiloiot/kilo-service-center/KC-DB/storage"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
	"github.com/Kiloiot/kilo-service-center/pkg/keycrypto"
)

// sqlLockEndpointSetup holds the endpoint row until the transaction ends.
// Setup changes, attachments, downlink reservations and the switch to the new
// rules all take this lock, so each of them sees the outcome of the others.
const sqlLockEndpointSetup = `
	SELECT id, tenant_id, owner_tenant_id, ep_eui, pre_attach, bidi, nwk_key, app_key, ` + endpointSetupColumns + `
	FROM endpoints WHERE tenant_id = $1 AND id = $2 FOR UPDATE`

// LockSetup returns the endpoint's setup and holds its row until the enclosing transaction ends.
func (r *EndPointRepository) LockSetup(ctx context.Context, tenantID, endpointID int64) (*models.EndpointSetup, error) {
	return lockEndpointSetup(ctx, r.db, r.cipher, tenantID, endpointID)
}

func lockEndpointSetup(
	ctx context.Context, q sqlx.QueryerContext, cipher keycrypto.Cipher, tenantID, endpointID int64,
) (*models.EndpointSetup, error) {
	setup := &models.EndpointSetup{}
	err := sqlx.GetContext(ctx, q, setup, sqlLockEndpointSetup, tenantID, endpointID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, storage.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %w", errWrapLockEndpointSetup, err)
	}
	if setup.NwkSnKey, err = decryptKeyMaterial(cipher, setup.NwkSnKey); err != nil {
		return nil, err
	}
	if setup.AppKey, err = decryptKeyMaterial(cipher, setup.AppKey); err != nil {
		return nil, err
	}
	return setup, nil
}

const sqlDropKeyChain = `DELETE FROM application_session_keys WHERE tenant_id = $1 AND endpoint_id = $2`

const (
	sqlEndSession = `
		UPDATE endpoint_sessions SET status = 'terminated', ended_at = $3, updated_at = $3
		WHERE tenant_id = $1 AND endpoint_id = $2 AND status = 'active'`
	sqlRestartHighestNumber = `UPDATE endpoints SET packet_cnt = 0, updated_at = $3 WHERE tenant_id = $1 AND id = $2`
	sqlForgetProvenNumber   = `
		DELETE FROM application_packet_counters
		WHERE tenant_id = $1 AND endpoint_id = $2 AND counter_kind = 'network'`
)

// restartSession begins the session of a pre-attached endpoint anew: its network key is its session key, so a
// new one ends the session an earlier join left behind and the packet numbers known of the old key.
func restartSession(ctx context.Context, q sqlx.ExtContext, now time.Time, tenantID, endpointID int64) error {
	for _, step := range []struct {
		errWrap, statement string
		args               []any
	}{
		{errWrapEndEndpointSession, sqlEndSession, []any{tenantID, endpointID, now}},
		{errWrapRestartPacketCounter, sqlRestartHighestNumber, []any{tenantID, endpointID, now}},
		{errWrapForgetProvenNumber, sqlForgetProvenNumber, []any{tenantID, endpointID}},
	} {
		if _, err := q.ExecContext(ctx, step.statement, step.args...); err != nil {
			return fmt.Errorf("%s: %w", step.errWrap, err)
		}
	}
	return nil
}

const sqlKeyChainCheck = `SELECT app_key_check FROM application_session_keys WHERE tenant_id = $1 AND endpoint_id = $2`

// recognizeHeldAppKey turns a typed application key the endpoint's key chain follows into a key kept as it is,
// under the row lock the save holds: the chain outlives the stored key once it is erased.
func (r *EndPointRepository) recognizeHeldAppKey(
	ctx context.Context, q sqlx.ExtContext, tenantID, endpointID int64, edit models.EndpointSetupEdit,
) (models.EndpointSetupEdit, error) {
	if edit.AppKeyEdit != models.KeyReplaced || len(edit.AppKeyCheck) == 0 {
		return edit, nil
	}
	var followed []byte
	err := sqlx.GetContext(ctx, q, &followed, sqlKeyChainCheck, tenantID, endpointID)
	if errors.Is(err, sql.ErrNoRows) {
		return edit, nil
	}
	if err != nil {
		return edit, fmt.Errorf("%s: %w", errWrapReadKeyChain, err)
	}
	if bytes.Equal(followed, edit.AppKeyCheck) {
		edit.AppKey, edit.AppKeyEdit = nil, models.KeyAlreadyHeld
	}
	return edit, nil
}

// changeEndpointSetup locks the endpoint and applies the edit to its setup; it
// refuses a change while the endpoint is moving to the new rules.
func (r *EndPointRepository) changeEndpointSetup(
	ctx context.Context, q sqlx.ExtContext, tenantID, endpointID int64, edit models.EndpointSetupEdit,
) (*models.EndpointSetup, error) {
	stored, err := lockEndpointSetup(ctx, q, r.cipher, tenantID, endpointID)
	if err != nil {
		return nil, err
	}
	if edit, err = r.recognizeHeldAppKey(ctx, q, tenantID, endpointID, edit); err != nil {
		return nil, err
	}
	next := stored.With(edit)
	if next.RulesStatus.New() && !next.Bidi && !next.PreAttach {
		return nil, storage.ErrSendOnlyNeedsPermanentKey
	}
	if next.SetupNumber != stored.SetupNumber && stored.RulesStatus.HoldsSetup() {
		return nil, storage.ErrEndpointDraining
	}
	newNetworkKey := !bytes.Equal(next.NwkSnKey, stored.NwkSnKey)
	newAppKey := edit.AppKeyEdit != models.KeyKept && edit.AppKeyEdit != models.KeyAlreadyHeld && !bytes.Equal(next.AppKey, stored.AppKey)
	if newAppKey {
		if _, err := q.ExecContext(ctx, sqlDropKeyChain, tenantID, endpointID); err != nil {
			return nil, fmt.Errorf("%s: %w", errWrapDropKeyChain, err)
		}
	}
	if newAppKey || newNetworkKey {
		if err := (&UplinkClassifierReset{db: q}).ForgetEndpoint(ctx, tenantID, endpointID); err != nil {
			return nil, err
		}
	}
	if next.PreAttach && newNetworkKey {
		if err := restartSession(ctx, q, r.clock.Now(), tenantID, endpointID); err != nil {
			return nil, err
		}
		next.HasSession = false
	}
	if next.SetupNumber != stored.SetupNumber {
		if err := cancelPendingJoins(ctx, q, r.clock.Now(), tenantID, endpointID); err != nil {
			return nil, err
		}
	}
	return next, nil
}

// sealedEndpointKeys are the key columns of a setup; an absent key is SQL NULL.
func (r *EndPointRepository) sealedEndpointKeys(setup *models.EndpointSetup) (nwkSnKey, appKey interface{}, err error) {
	sealedNwk, err := encryptKeyMaterial(r.cipher, setup.NwkSnKey)
	if err != nil {
		return nil, nil, err
	}
	sealedApp, err := encryptKeyMaterial(r.cipher, setup.AppKey)
	if err != nil {
		return nil, nil, err
	}
	return nullableByteParam(sealedNwk), nullableByteParam(sealedApp), nil
}
