package bssciservices

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/blueprint"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/bssci"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

// joinProof is the reserved join a copy is checked under.
type joinProof struct {
	record bssci.AttachSessionRecord
}

type joinProofKey struct{}

func withJoinProof(ctx context.Context, proof joinProof) context.Context {
	return context.WithValue(ctx, joinProofKey{}, proof)
}

func joinProofOf(ctx context.Context) (joinProof, error) {
	proof, ok := ctx.Value(joinProofKey{}).(joinProof)
	if !ok {
		return joinProof{}, errNoJoinProof
	}
	return proof, nil
}

// JoinedKeySource resolves application session keys as a reserved join will leave them; it reads, never writes.
type JoinedKeySource struct {
	keys *ApplicationSessionKeySource
}

// NewJoinedKeySource creates the source over the same stored endpoints and key chain the present keys come from.
func NewJoinedKeySource(endpoints EndpointProvisioningReader, chain ForwardSessionKeyStore) (*JoinedKeySource, error) {
	if endpoints == nil {
		return nil, errNilProvisioningReader
	}
	if chain == nil {
		return nil, errNilForwardSessionKeyStore
	}
	keys, err := NewApplicationSessionKeySource(joinedEndpoints{endpoints}, attachedOverTheAir{}, joinedChain{endpoints: endpoints, chain: chain})
	if err != nil {
		return nil, err
	}
	return &JoinedKeySource{keys: keys}, nil
}

// ApplicationSession returns the key of the session the join in ctx opens.
func (s *JoinedKeySource) ApplicationSession(ctx context.Context, uplink *blueprint.Uplink, forwardSecret bool) (*blueprint.ApplicationSession, error) {
	return s.keys.ApplicationSession(ctx, uplink, forwardSecret)
}

// joinedEndpoints reads the endpoint as the completed join would leave it.
type joinedEndpoints struct{ stored EndpointProvisioningReader }

func (j joinedEndpoints) GetByID(ctx context.Context, id, tenantID int64) (*models.EndPoint, error) {
	former, err := j.stored.GetByID(ctx, id, tenantID)
	if err != nil {
		return nil, err
	}
	proof, err := joinProofOf(ctx)
	if err != nil {
		return nil, err
	}
	return joinedEndpoint(former, proof), nil
}

// joinedEndpoint is former with the attachment of the join.
func joinedEndpoint(former *models.EndPoint, proof joinProof) *models.EndPoint {
	joined := *former
	updates := proof.record.EndpointUpdates
	if updates.AttachCnt != nil {
		cnt := uint32(*updates.AttachCnt) //nolint:gosec // G115: AttachCnt is handler-validated to fit 24 bits
		joined.AttachCnt = &cnt
	}
	joined.Nonce, joined.Sign = updates.Nonce, updates.Sign
	return &joined
}

// attachedOverTheAir says the endpoint's session is an over-the-air one, which the join makes it.
type attachedOverTheAir struct{}

func (attachedOverTheAir) GetActive(context.Context, string) (*models.EndPointSession, error) {
	return &models.EndPointSession{}, nil
}

// joinedChain is the key the chain holds once the join is written.
type joinedChain struct {
	endpoints EndpointProvisioningReader
	chain     ForwardSessionKeyStore
}

func (c joinedChain) Get(ctx context.Context, tenantID, endpointID int64) (*models.ApplicationSessionKey, error) {
	reached, err := c.chain.Get(ctx, tenantID, endpointID)
	if err != nil && !errors.Is(err, storage.ErrNotFound) {
		return nil, err
	}
	former, err := c.endpoints.GetByID(ctx, endpointID, tenantID)
	if err != nil {
		return nil, err
	}
	if former.ApplicationKeyStatus != models.ApplicationKeyReady {
		return reached, notFoundWhenNil(reached)
	}
	proof, err := joinProofOf(ctx)
	if err != nil {
		return nil, err
	}
	next, err := chainStep(former, reached, joinedEndpoint(former, proof))
	if err != nil {
		return nil, storage.ErrNotFound
	}
	return next, nil
}

func (joinedChain) Save(context.Context, *models.ApplicationSessionKey) error {
	return errJoinedChainReadOnly
}

func notFoundWhenNil(key *models.ApplicationSessionKey) error {
	if key == nil {
		return storage.ErrNotFound
	}
	return nil
}

// SnapshotKeyUse reads the keys the pinned definition needs; none known when no definition is pinned or it cannot be read.
func SnapshotKeyUse(snapshot *models.DefinitionSnapshot) blueprint.KeyUse {
	if snapshot == nil || len(snapshot.Blueprint) == 0 {
		return blueprint.KeyUse{}
	}
	var definition models.Blueprint
	if err := json.Unmarshal(snapshot.Blueprint, &definition); err != nil {
		return blueprint.KeyUse{}
	}
	spec, err := blueprint.ParseSpec(definition.SpecJSON)
	if err != nil {
		return blueprint.KeyUse{}
	}
	return spec.KeyUse()
}
