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

// ApplicationSessionKeySource resolves the application session key of an
// endpoint from its application key, its over-the-air attachment in force and,
// for forward secrecy, the key chain it has reached.
type ApplicationSessionKeySource struct {
	endpoints EndpointProvisioningReader
	sessions  ActiveEndpointSessionReader
	chain     ForwardSessionKeyStore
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
	return &ApplicationSessionKeySource{endpoints: endpoints, sessions: sessions, chain: chain}, nil
}

// ApplicationSession returns the application session key of the endpoint's
// current session: its application key while pre-attached (§3.1.1), the key
// its over-the-air attachment derives (§3.1.2), or the forward secret key of
// that attachment (§3.2).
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
	if len(endpoint.AppKey) != miotycrypto.KeySize {
		return nil, &pkgblueprint.DecodeError{Token: pkgblueprint.ErrApplicationKeyMissing, Detail: detailNoApplicationKey}
	}
	appKeyCheck := applayer.KeyCheckValue(endpoint.AppKey)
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
		key, err = s.forwardSessionKey(ctx, endpoint, attachCnt, appKeyCheck)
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

// forwardSessionKey walks the endpoint's key chain to attachCnt; the chain
// starts from the application key at the first attachment seen, and only the
// key reached is kept.
func (s *ApplicationSessionKeySource) forwardSessionKey(
	ctx context.Context, endpoint *models.EndPoint, attachCnt uint32, appKeyCheck []byte,
) ([]byte, error) {
	reached, err := s.chain.Get(ctx, endpoint.TenantID, endpoint.ID)
	if err != nil && !errors.Is(err, storage.ErrNotFound) {
		return nil, fmt.Errorf("%w: %w", errLoadForwardSessionKey, err)
	}
	epEUI := endpoint.EUI.ToUint64()
	var key []byte
	switch {
	case reached == nil || !bytes.Equal(reached.AppKeyCheck, appKeyCheck):
		key, err = applayer.OverTheAirSessionKey(endpoint.AppKey, epEUI, attachCnt, endpoint.Nonce, endpoint.Sign)
	case reached.AttachCnt == attachCnt:
		return reached.SessionKey, nil
	default:
		key, err = applayer.ForwardSessionKey(reached.SessionKey, epEUI, reached.AttachCnt, attachCnt,
			endpoint.Nonce, endpoint.Sign, func(step uint32) ([]byte, error) {
				return bssci.AttachSignature(epEUI, step, endpoint.NwkSnKey)
			})
	}
	if err != nil {
		return nil, err
	}
	if err := s.chain.Save(ctx, &models.ApplicationSessionKey{
		EndpointID: endpoint.ID, TenantID: endpoint.TenantID, AppKeyCheck: appKeyCheck, AttachCnt: attachCnt, SessionKey: key,
	}); err != nil {
		return nil, fmt.Errorf("%w: %w", errSaveForwardSessionKey, err)
	}
	return key, nil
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
