package bssciservices

import (
	"bytes"
	"context"
	"errors"
	"fmt"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/applayer"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/blueprint"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/miotycrypto"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

// ForwardKeyTx moves an endpoint's forward secret key chain inside the join's transaction.
type ForwardKeyTx interface {
	GetEndpoint(ctx context.Context, id, tenantID int64) (*models.EndPoint, error)
	GetApplicationSessionKey(ctx context.Context, tenantID, endpointID int64) (*models.ApplicationSessionKey, error)
	SaveApplicationSessionKey(ctx context.Context, key *models.ApplicationSessionKey) error
	DeleteApplicationSessionKey(ctx context.Context, tenantID, endpointID int64) error
	MarkApplicationKeyNeedsNew(ctx context.Context, tenantID, endpointID int64) error
	EraseApplicationKey(ctx context.Context, tenantID, endpointID int64) error
}

// KeyUseReader tells which application keys the definition of a stored endpoint needs.
type KeyUseReader interface {
	KeyUseOfEndpoint(ctx context.Context, tenantID, endpointID int64) (blueprint.KeyUse, error)
}

// forwardKeyChain moves key chains at completed joins.
type forwardKeyChain struct{}

// advance makes the key of the join just written. The step starts from the attachment in force before
// the join; a step that cannot be made never fails the join: an endpoint with a rolling format, or an erased original key, then needs
// a new key, any other keeps its key and loses a chain that cannot be continued.
// former is the endpoint as it was before the join wrote its attachment.
func (c forwardKeyChain) advance(ctx context.Context, tx ForwardKeyTx, former *models.EndPoint, use blueprint.KeyUse) error {
	if former.ApplicationKeyStatus != models.ApplicationKeyReady {
		return nil
	}
	reached, err := tx.GetApplicationSessionKey(ctx, former.TenantID, former.ID)
	if err != nil && !errors.Is(err, storage.ErrNotFound) {
		return fmt.Errorf("%w: %w", errLoadForwardSessionKey, err)
	}
	endpoint, err := tx.GetEndpoint(ctx, former.ID, former.TenantID)
	if err != nil {
		return fmt.Errorf("%w: %w", errLoadEndpointProvisioning, err)
	}
	next, err := chainStep(former, reached, endpoint)
	if err != nil {
		return c.cannotStep(ctx, tx, former, use)
	}
	if err := tx.SaveApplicationSessionKey(ctx, next); err != nil {
		return fmt.Errorf("%w: %w", errSaveForwardSessionKey, err)
	}
	return c.eraseWhenRolling(ctx, tx, former, use)
}

// chainStep is the key the chain holds once the join that left the endpoint as joined is written: it starts from the
// attachment in force before the join (former, with the chain's key reached) and steps to the attachment of joined.
// Both the write at the join and the check of a reading under a reserved join take it from here.
func chainStep(former *models.EndPoint, reached *models.ApplicationSessionKey, joined *models.EndPoint) (*models.ApplicationSessionKey, error) {
	check, held := keyCheckOf(former, reached)
	attachCnt := joined.OverTheAirAttachCounter()
	if !held || attachCnt == nil {
		return nil, errChainCannotStep
	}
	present, err := presentStep(former, reached, check)
	if err != nil {
		return nil, err
	}
	stepping := *joined
	stepping.AppKey = former.AppKey
	key, err := nextForwardKey(&stepping, present, *attachCnt, check)
	if err != nil {
		return nil, err
	}
	return &models.ApplicationSessionKey{EndpointID: former.ID, TenantID: former.TenantID, AppKeyCheck: check, AttachCnt: *attachCnt, SessionKey: key}, nil
}

func (forwardKeyChain) cannotStep(ctx context.Context, tx ForwardKeyTx, former *models.EndPoint, use blueprint.KeyUse) error {
	if use.Rolling || len(former.AppKey) == 0 {
		return tx.MarkApplicationKeyNeedsNew(ctx, former.TenantID, former.ID)
	}
	return tx.DeleteApplicationSessionKey(ctx, former.TenantID, former.ID)
}

// keyCheckOf identifies the application key the chain follows: the stored key, or after its erasure the one the chain kept.
func keyCheckOf(endpoint *models.EndPoint, reached *models.ApplicationSessionKey) ([]byte, bool) {
	if len(endpoint.AppKey) == miotycrypto.KeySize {
		return applayer.KeyCheckValue(endpoint.AppKey), true
	}
	if reached != nil {
		return reached.AppKeyCheck, true
	}
	return nil, false
}

// chainFingerprint names the counter of the application key the chain follows, false when no key is known.
func chainFingerprint(endpoint *models.EndPoint, reached *models.ApplicationSessionKey) (models.KeyFingerprint, bool) {
	check, held := keyCheckOf(endpoint, reached)
	if !held {
		return nil, false
	}
	return models.KeyFingerprint(applayer.CounterFingerprint(check, endpoint.EUI.ToUint64())), true
}

// presentStep is the key the attachment in force before the join holds: the chain's, or the one that
// attachment derives from the original key; nil for an endpoint that never joined with this key.
func presentStep(former *models.EndPoint, reached *models.ApplicationSessionKey, check []byte) (*models.ApplicationSessionKey, error) {
	if reached != nil && bytes.Equal(reached.AppKeyCheck, check) {
		return reached, nil
	}
	formerCnt := former.OverTheAirAttachCounter()
	if formerCnt == nil {
		return nil, nil
	}
	key, err := applayer.OverTheAirSessionKey(former.AppKey, former.EUI.ToUint64(), *formerCnt, former.Nonce, former.Sign)
	if err != nil {
		return nil, err
	}
	return &models.ApplicationSessionKey{AppKeyCheck: check, AttachCnt: *formerCnt, SessionKey: key}, nil
}

// eraseWhenRolling removes the original application key once its formats use only the rolling key.
func (forwardKeyChain) eraseWhenRolling(ctx context.Context, tx ForwardKeyTx, endpoint *models.EndPoint, use blueprint.KeyUse) error {
	if len(endpoint.AppKey) != miotycrypto.KeySize || !use.Known || !use.Rolling || use.Fixed {
		return nil
	}
	return tx.EraseApplicationKey(ctx, endpoint.TenantID, endpoint.ID)
}
