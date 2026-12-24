package bssciservices

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strconv"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/applayer"
	pkgblueprint "github.com/Kiloiot/kilo-service-center/KC-Core/pkg/blueprint"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/bssci"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/miotycrypto"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

// EndpointProvisioningReader reads an endpoint's provisioning: its keys and
// the nonce, signature and counter of its last over-the-air attach.
type EndpointProvisioningReader interface {
	GetByID(ctx context.Context, id int64, tenantID int64) (*models.EndPoint, error)
}

// ForwardSessionKeyStore keeps the forward secret application session key each endpoint has reached (AL 1.1.0 §3.2).
type ForwardSessionKeyStore interface {
	Get(ctx context.Context, tenantID, endpointID int64) (*models.ApplicationSessionKey, error)
	Save(ctx context.Context, key *models.ApplicationSessionKey) error
}

// forwardKeyReader opens the forward secret key of an endpoint's current attachment.
type forwardKeyReader interface {
	read(ctx context.Context, endpoint *models.EndPoint, attachCnt uint32, appKeyCheck []byte) ([]byte, error)
}

// keepingForwardKeys is the previous rules: a read walks the chain and keeps the key it reached.
type keepingForwardKeys struct{ chain ForwardSessionKeyStore }

// derivingForwardKeys is the new rules: the chain moves at a completed join, a read only looks.
type derivingForwardKeys struct{ chain ForwardSessionKeyStore }

// ApplicationSessionKeySource resolves the application session key of an
// endpoint from its application key, its over-the-air attachment in force and,
// for forward secrecy, the key chain it has reached.
type ApplicationSessionKeySource struct {
	endpoints EndpointProvisioningReader
	sessions  ActiveEndpointSessionReader
	chain     ForwardSessionKeyStore
	forward   models.ByRules[forwardKeyReader]
}

// NewApplicationSessionKeySource creates the source the blueprint decoder opens protected payloads with.
func NewApplicationSessionKeySource(
	endpoints EndpointProvisioningReader, sessions ActiveEndpointSessionReader, chain ForwardSessionKeyStore,
) (*ApplicationSessionKeySource, error) {
	if endpoints == nil {
		return nil, errNilProvisioningReader
	}
	if sessions == nil {
		return nil, errNilActiveSessionReader
	}
	if chain == nil {
		return nil, errNilForwardSessionKeyStore
	}
	return &ApplicationSessionKeySource{
		endpoints: endpoints, sessions: sessions, chain: chain,
		forward: models.ByRules[forwardKeyReader]{Previous: keepingForwardKeys{chain}, Active: derivingForwardKeys{chain}},
	}, nil
}

// ApplicationSession returns the application session key of the endpoint's
// current session: its application key while pre-attached (AL 1.1.0 §3.1.1), the key
// its over-the-air attachment derives (AL 1.1.0 §3.1.2), or the forward secret key of
// that attachment (AL 1.1.0 §3.2).
func (s *ApplicationSessionKeySource) ApplicationSession(
	ctx context.Context, uplink *pkgblueprint.Uplink, forwardSecret bool,
) (*pkgblueprint.ApplicationSession, error) {
	endpoint, err := s.endpoints.GetByID(ctx, uplink.EndpointID, uplink.TenantID)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errLoadEndpointProvisioning, err)
	}
	if endpoint == nil {
		return nil, fmt.Errorf("%w: %w", errLoadEndpointProvisioning, storage.ErrNotFound)
	}
	appKeyCheck, err := s.applicationKeyCheck(ctx, endpoint, forwardSecret)
	if err != nil {
		return nil, err
	}
	attachCnt, overTheAir, err := s.overTheAirAttachment(ctx, endpoint)
	if err != nil {
		return nil, err
	}
	var key []byte
	switch {
	case !overTheAir && forwardSecret:
		return nil, &pkgblueprint.DecodeError{Token: pkgblueprint.ErrForwardSecrecyNeedsAttach, Detail: detailPreAttached}
	case !overTheAir:
		key = endpoint.AppKey
	case forwardSecret:
		key, err = s.forward.For(endpoint.RulesStatus).read(ctx, endpoint, attachCnt, appKeyCheck)
	default:
		key, err = applayer.OverTheAirSessionKey(endpoint.AppKey, endpoint.EUI.ToUint64(), attachCnt, endpoint.Nonce, endpoint.Sign)
	}
	if err != nil {
		return nil, sessionKeyRefusal(err)
	}
	return &pkgblueprint.ApplicationSession{Key: key, AppKeyCheck: appKeyCheck, SessionKeyCheck: applayer.KeyCheckValue(key)}, nil
}

// overTheAirAttachment is the attach counter of the over-the-air attachment in
// force, if one is: an endpoint with an active session attached over the air,
// the same rule the network session key follows.
func (s *ApplicationSessionKeySource) overTheAirAttachment(ctx context.Context, endpoint *models.EndPoint) (uint32, bool, error) {
	session, err := s.sessions.GetActive(ctx, strconv.FormatInt(endpoint.ID, 10))
	if errors.Is(err, storage.ErrNotFound) || (err == nil && session == nil) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, fmt.Errorf("%w: %w", errLoadEndpointSession, err)
	}
	attachCnt := endpoint.OverTheAirAttachCounter()
	if attachCnt == nil {
		return 0, false, errSessionWithoutAttachCounter
	}
	return *attachCnt, true, nil
}

// applicationKeyCheck identifies the application key an endpoint's keys follow. On the new rules a key
// the chain replaced is still the one the chain follows; one the chain cannot continue opens nothing.
func (s *ApplicationSessionKeySource) applicationKeyCheck(ctx context.Context, endpoint *models.EndPoint, forwardSecret bool) ([]byte, error) {
	if len(endpoint.AppKey) == miotycrypto.KeySize {
		if endpoint.RulesStatus.New() && forwardSecret && endpoint.ApplicationKeyStatus == models.ApplicationKeyNeedsNewKey {
			return nil, &pkgblueprint.DecodeError{Token: pkgblueprint.ErrSessionKeyUnreachable, Detail: detailNeedsNewKey}
		}
		return applayer.KeyCheckValue(endpoint.AppKey), nil
	}
	if !endpoint.RulesStatus.New() || !forwardSecret {
		return nil, &pkgblueprint.DecodeError{Token: pkgblueprint.ErrApplicationKeyMissing, Detail: detailNoApplicationKey}
	}
	reached, err := s.chain.Get(ctx, endpoint.TenantID, endpoint.ID)
	if errors.Is(err, storage.ErrNotFound) || (err == nil && endpoint.ApplicationKeyStatus != models.ApplicationKeyReady) {
		return nil, &pkgblueprint.DecodeError{Token: pkgblueprint.ErrApplicationKeyMissing, Detail: detailNoApplicationKey}
	}
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errLoadForwardSessionKey, err)
	}
	return reached.AppKeyCheck, nil
}

// read walks the endpoint's key chain to attachCnt; the chain starts from the application key at the
// first attachment seen, and only the key reached is kept.
func (r keepingForwardKeys) read(ctx context.Context, endpoint *models.EndPoint, attachCnt uint32, appKeyCheck []byte) ([]byte, error) {
	reached, err := r.chain.Get(ctx, endpoint.TenantID, endpoint.ID)
	if err != nil && !errors.Is(err, storage.ErrNotFound) {
		return nil, fmt.Errorf("%w: %w", errLoadForwardSessionKey, err)
	}
	key, err := nextForwardKey(endpoint, reached, attachCnt, appKeyCheck)
	if err != nil {
		return nil, err
	}
	if reached != nil && bytes.Equal(reached.AppKeyCheck, appKeyCheck) && reached.AttachCnt == attachCnt {
		return key, nil
	}
	if err := r.chain.Save(ctx, &models.ApplicationSessionKey{
		EndpointID: endpoint.ID, TenantID: endpoint.TenantID, AppKeyCheck: appKeyCheck, AttachCnt: attachCnt, SessionKey: key,
	}); err != nil {
		return nil, fmt.Errorf("%w: %w", errSaveForwardSessionKey, err)
	}
	return key, nil
}

// read returns the key of the current join: the chain's key when it has reached it, otherwise the key
// the chain derives; nothing is stored by a read, and a missing original key is never replaced by a restart.
func (r derivingForwardKeys) read(ctx context.Context, endpoint *models.EndPoint, attachCnt uint32, appKeyCheck []byte) ([]byte, error) {
	reached, err := r.chain.Get(ctx, endpoint.TenantID, endpoint.ID)
	if err != nil && !errors.Is(err, storage.ErrNotFound) {
		return nil, fmt.Errorf("%w: %w", errLoadForwardSessionKey, err)
	}
	if len(endpoint.AppKey) != miotycrypto.KeySize && (reached == nil || reached.AttachCnt > attachCnt) {
		return nil, &pkgblueprint.DecodeError{Token: pkgblueprint.ErrSessionKeyUnreachable, Detail: detailNeedsNewKey}
	}
	return nextForwardKey(endpoint, reached, attachCnt, appKeyCheck)
}

// nextForwardKey is the key an endpoint's chain holds at attachCnt: the chain starts from the
// application key at the first attachment seen, and only the key reached is kept.
func nextForwardKey(endpoint *models.EndPoint, reached *models.ApplicationSessionKey, attachCnt uint32, appKeyCheck []byte) ([]byte, error) {
	epEUI := endpoint.EUI.ToUint64()
	switch {
	case reached == nil || !bytes.Equal(reached.AppKeyCheck, appKeyCheck):
		return applayer.OverTheAirSessionKey(endpoint.AppKey, epEUI, attachCnt, endpoint.Nonce, endpoint.Sign)
	case reached.AttachCnt == attachCnt:
		return reached.SessionKey, nil
	default:
		return applayer.ForwardSessionKey(reached.SessionKey, epEUI, reached.AttachCnt, attachCnt,
			endpoint.Nonce, endpoint.Sign, func(step uint32) ([]byte, error) {
				return bssci.AttachSignature(epEUI, step, endpoint.NwkSnKey)
			})
	}
}

// sessionKeyRefusal names the session keys the endpoint's attachment cannot give with their tokens.
func sessionKeyRefusal(err error) error {
	switch {
	case errors.Is(err, applayer.ErrNonceMismatch):
		return &pkgblueprint.DecodeError{Token: pkgblueprint.ErrAttachmentNonceMismatch, Detail: err.Error()}
	case errors.Is(err, applayer.ErrAttachCounterOrder), errors.Is(err, applayer.ErrTooManySteps):
		return &pkgblueprint.DecodeError{Token: pkgblueprint.ErrSessionKeyUnreachable, Detail: err.Error()}
	}
	return err
}
