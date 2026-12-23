package bssciservices

import (
	"bytes"
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/Kiloiot/kilo-service-center/KC-Core/internal/services/bssci/blueprint"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/applayer"
	pkgblueprint "github.com/Kiloiot/kilo-service-center/KC-Core/pkg/blueprint"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/bssci"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/logger"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/testutil"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// ownerEndpointRepo answers the owner-scoped endpoint read the decode step makes.
type ownerEndpointRepo struct {
	*uplinkIngestEndpointRepo
}

func (r *ownerEndpointRepo) GetByEUI(_ context.Context, _ int64, _ []byte) (*models.EndPoint, error) {
	return r.endpoints[uplinkIngestTestEpEUI], nil
}

func (r *ownerEndpointRepo) GetByID(_ context.Context, id, tenantID int64) (*models.EndPoint, error) {
	endpoint := r.endpoints[uplinkIngestTestEpEUI]
	if endpoint.ID != id || endpoint.TenantID != tenantID {
		return nil, storage.ErrNotFound
	}
	return endpoint, nil
}

// uplinkPacketCounters keeps the packet counters an ingest test's endpoint has reached.
type uplinkPacketCounters struct {
	reached map[models.PacketCounterKind]models.ApplicationPacketCounter
}

func (c *uplinkPacketCounters) Get(_ context.Context, _, _ int64, kind models.PacketCounterKind) (*models.ApplicationPacketCounter, error) {
	counter, ok := c.reached[kind]
	if !ok {
		return nil, storage.ErrNotFound
	}
	return &counter, nil
}

func (c *uplinkPacketCounters) Advance(_ context.Context, counter *models.ApplicationPacketCounter) (bool, error) {
	if last, ok := c.reached[counter.Kind]; ok && last.Counter >= counter.Counter {
		return false, nil
	}
	if c.reached == nil {
		c.reached = map[models.PacketCounterKind]models.ApplicationPacketCounter{}
	}
	c.reached[counter.Kind] = *counter
	return true, nil
}

// snapshotOnlyOff answers every tenant with the switch off.
type snapshotOnlyOff struct{}

func (snapshotOnlyOff) IsSnapshotOnly(context.Context, int64) (bool, error) { return false, nil }

// ingestWithSnapshot ingests payload for a pre-attached endpoint with appKey whose adopted blueprint is spec.
func ingestWithSnapshot(t *testing.T, spec string, payload *bssci.UplinkPayload, appKey []byte) models.UplinkPersistRequest {
	t.Helper()
	snapshot, err := json.Marshal(models.BlueprintSnapshot{
		SpecJSON:  json.RawMessage(spec),
		Version:   "2.1",
		TypeEUI:   "70B3D59CD00000A1",
		AdoptedAt: time.Now().UTC(),
	})
	require.NoError(t, err)
	repo := &ownerEndpointRepo{uplinkIngestEndpointRepo: &uplinkIngestEndpointRepo{endpoints: map[uint64]*models.EndPoint{
		uplinkIngestTestEpEUI: {ID: 1, TenantID: uplinkIngestTestTenantID, OwnerTenantID: uplinkIngestTestTenantID,
			BlueprintSnapshot: snapshot, AppKey: appKey},
	}}}
	owners, err := NewEndpointOwnerResolver(repo)
	require.NoError(t, err)
	store := &fakeUplinkStore{}
	resolver, err := blueprint.NewResolverService(logger.NewNop(), nil, snapshotOnlyOff{})
	require.NoError(t, err)
	keys, err := NewApplicationSessionKeySource(repo, sessionKeySessions{}, &memoryChain{})
	require.NoError(t, err)
	decoder, err := blueprint.NewDecoderService(logger.NewNop(), blueprint.ApplicationLayer{
		Keys: keys, Counters: &uplinkPacketCounters{}, DuplicateWindow: testUplinkWindows.Duplicate,
	})
	require.NoError(t, err)
	svc, err := NewUplinkIngestService(store, testUplinkWindows, allChannels(), nil,
		&fakeOrgResolver{defaultOrgByTenant: map[int64]uuid.UUID{uplinkIngestTestTenantID: uuid.New()}}, nil, repo, owners,
		resolver, decoder,
		&recordingDownlinkAcks{}, logger.NewNop(), uplinkIngestTestTenantID, 0)
	require.NoError(t, err)
	format := uint8(0)
	payload.Format = &format

	_, err = svc.Ingest(testutil.TestContextWithTenant(uplinkIngestTestTenantID), payload,
		bssci.UplinkIngestOptions{Source: bssci.UplinkSourceBSSCI})
	require.NoError(t, err)
	require.Len(t, store.requests, 1)
	return store.requests[0]
}

// TC-CM-109
func TestUplinkIngest_SnapshotWithoutSourceWritesNoBlueprintReference(t *testing.T) {
	msg := ingestWithSnapshot(t, `{"version":"2.1","typeEui":"70B3D59CD00000A1",
		"uplink":[{"id":0,"payload":[{"name":"t","size":24,"type":"uint"}]}]}`, buildUplinkPayload(), nil).Message

	assert.Equal(t, pkgblueprint.DecodeStatusSuccess, msg.DecodeStatus, "the snapshot decodes")
	assert.Nil(t, msg.BlueprintVersionID, "no catalog blueprint to reference: blueprint_version_id stays NULL")
}

// protectedSpec reads a 24-bit value from a payload protected in authenticity mode.
const protectedSpec = `{"version":"2.1","typeEui":"70B3D59CD00000A1",
	"uplink":[{"id":0,"crypto":17,"payload":[{"name":"t","size":24,"type":"uint"}]}]}`

// signedUplink protects plaintext in authenticity mode under appKey, as the endpoint would.
func signedUplink(t *testing.T, appKey, plaintext []byte) *bssci.UplinkPayload {
	t.Helper()
	payload := buildUplinkPayload()
	ciphertext, err := applayer.CryptUplink(appKey, payload.EpEUI, payload.PacketCnt, plaintext)
	require.NoError(t, err)
	signature, err := applayer.UplinkSignature(appKey, payload.EpEUI, payload.PacketCnt, ciphertext)
	require.NoError(t, err)
	payload.UserData = append(ciphertext, signature...)
	return payload
}

func TestUplinkIngest_AProtectedPayloadIsDecodedWithTheApplicationKey(t *testing.T) {
	appKey := bytes.Repeat([]byte{0xA5}, 16)
	payload := signedUplink(t, appKey, []byte{0x01, 0x02, 0x03})
	sent := bytes.Clone(payload.UserData)

	request := ingestWithSnapshot(t, protectedSpec, payload, appKey)

	assert.Equal(t, sent, []byte(request.Message.UserData), "the payload is delivered as received")
	assert.Equal(t, allChannels(), request.Channels)
	require.Equal(t, pkgblueprint.DecodeStatusSuccess, request.Message.DecodeStatus, request.Message.DecodeErrorCode)
	assert.JSONEq(t, `{"t":66051}`, string(request.Message.DecodedPayload))
}

func TestUplinkIngest_AProtectedPayloadIsRefusedWithoutItsKey(t *testing.T) {
	appKey := bytes.Repeat([]byte{0xA5}, 16)
	tests := []struct {
		name     string
		stored   []byte
		tamper   bool
		wantCode string
	}{
		{"no application key", nil, false, pkgblueprint.ErrApplicationKeyMissing},
		{"another application key", bytes.Repeat([]byte{0x5A}, 16), false, pkgblueprint.ErrApplicationSignatureMismatch},
		{"altered payload", appKey, true, pkgblueprint.ErrApplicationSignatureMismatch},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			payload := signedUplink(t, appKey, []byte{0x01, 0x02, 0x03})
			if tt.tamper {
				payload.UserData[0] ^= 0x01
			}
			sent := bytes.Clone(payload.UserData)

			request := ingestWithSnapshot(t, protectedSpec, payload, tt.stored)

			assert.Equal(t, sent, []byte(request.Message.UserData))
			assert.Equal(t, allChannels(), request.Channels)
			assert.Equal(t, pkgblueprint.DecodeStatusFailed, request.Message.DecodeStatus)
			assert.Equal(t, tt.wantCode, request.Message.DecodeErrorCode)
			assert.Nil(t, request.Message.DecodedPayload)
		})
	}
}
