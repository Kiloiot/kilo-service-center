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
// sent for an endpoint.
type networkSessionKeySource struct {
	sessions ActiveEndpointSessionReader
}

// NewNetworkSessionKeySource creates the source attach propagation draws the
// network session key from.
func NewNetworkSessionKeySource(sessions ActiveEndpointSessionReader) (bssci.NetworkSessionKeySource, error) {
	if sessions == nil {
		return nil, errNilActiveSessionReader
	}
	return &networkSessionKeySource{sessions: sessions}, nil
}

// NetworkSessionKey returns the session key a base station needs (radio spec
// §3.7.1.2): the key of the endpoint's over-the-air session while one is
// recorded, otherwise its pre-shared key, which is the session key of a
// pre-attached endpoint (§3.7.1.3). The pre-shared key of an endpoint that
// attached over the air stays in the service center, even after it is edited.
func (k *networkSessionKeySource) NetworkSessionKey(ctx context.Context, endpoint *models.EndPoint) ([]byte, error) {
	session, err := k.sessions.GetActive(ctx, strconv.FormatInt(endpoint.ID, 10))
	if errors.Is(err, storage.ErrNotFound) || (err == nil && session == nil) {
		return endpoint.NwkSnKey, nil
	}
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errLoadEndpointSession, err)
	}
	if len(session.SessionKey) != endpointKeyLength {
		return nil, errInvalidActiveSessionKey
	}
	return session.SessionKey, nil
}
