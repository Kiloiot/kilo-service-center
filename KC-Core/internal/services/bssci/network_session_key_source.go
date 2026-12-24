package bssciservices

import (
	"context"
	"errors"
	"fmt"
	"strconv"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/bssci"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

// ActiveEndpointSessionReader reads the endpoint session currently in force.
type ActiveEndpointSessionReader interface {
	GetActive(ctx context.Context, endpointID string) (*models.EndPointSession, error)
}

// networkSessionKeySource resolves the network session key base stations are
// sent for an endpoint on the previous rules.
type networkSessionKeySource struct {
	sessions ActiveEndpointSessionReader
}

// joinedNetworkSessionKeySource resolves it on the new rules: a joined
// endpoint's session key, the provisioned key only for a pre-attached one.
type joinedNetworkSessionKeySource struct {
	sessions ActiveEndpointSessionReader
}

// rulesNetworkSessionKeySource picks the source by the endpoint's rules.
type rulesNetworkSessionKeySource models.ByRules[bssci.NetworkSessionKeySource]

func (r rulesNetworkSessionKeySource) NetworkSessionKey(ctx context.Context, endpoint *models.EndPoint) ([]byte, error) {
	return models.ByRules[bssci.NetworkSessionKeySource](r).For(endpoint.RulesStatus).NetworkSessionKey(ctx, endpoint)
}

// NewNetworkSessionKeySource creates the source attach propagation draws the
// network session key from.
func NewNetworkSessionKeySource(sessions ActiveEndpointSessionReader) (bssci.NetworkSessionKeySource, error) {
	if sessions == nil {
		return nil, errNilActiveSessionReader
	}
	return rulesNetworkSessionKeySource{
		Previous: &networkSessionKeySource{sessions: sessions},
		Active:   &joinedNetworkSessionKeySource{sessions: sessions},
	}, nil
}

// NetworkSessionKey returns the session key a base station needs (radio spec
// §3.7.1.2): the key of the endpoint's over-the-air session while one is
// recorded, otherwise its pre-shared key, which is the session key of a
// pre-attached endpoint (§3.7.1.3). The pre-shared key of an endpoint that
// attached over the air stays in the service center, even after it is edited,
// and also when the session it was read with has ended since.
func (k *networkSessionKeySource) NetworkSessionKey(ctx context.Context, endpoint *models.EndPoint) ([]byte, error) {
	session, err := activeSessionOf(ctx, k.sessions, endpoint)
	if err != nil {
		return nil, err
	}
	if session == nil && endpoint.HasSession && !endpoint.PreAttach {
		return nil, bssci.ErrAwaitingJoin
	}
	if session == nil {
		return endpoint.NwkSnKey, nil
	}
	return session.SessionKey, nil
}

// NetworkSessionKey never falls back to the provisioned key of an endpoint that joins over the air.
func (k *joinedNetworkSessionKeySource) NetworkSessionKey(ctx context.Context, endpoint *models.EndPoint) ([]byte, error) {
	if endpoint.PreAttach {
		return endpoint.NwkSnKey, nil
	}
	session, err := activeSessionOf(ctx, k.sessions, endpoint)
	if err != nil {
		return nil, err
	}
	if session == nil {
		return nil, bssci.ErrAwaitingJoin
	}
	return session.SessionKey, nil
}

// activeSessionOf returns the endpoint's session in force with a valid key; nil when it has none.
func activeSessionOf(ctx context.Context, sessions ActiveEndpointSessionReader, endpoint *models.EndPoint) (*models.EndPointSession, error) {
	session, err := sessions.GetActive(ctx, strconv.FormatInt(endpoint.ID, 10))
	if errors.Is(err, storage.ErrNotFound) || (err == nil && session == nil) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errLoadEndpointSession, err)
	}
	if len(session.SessionKey) != endpointKeyLength {
		return nil, errInvalidActiveSessionKey
	}
	return session, nil
}
