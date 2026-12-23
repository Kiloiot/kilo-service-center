package bssciservices

import (
	"context"
	"encoding/binary"
	"encoding/hex"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/applayer"
	pkgblueprint "github.com/Kiloiot/kilo-service-center/KC-Core/pkg/blueprint"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/bssci"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/testutil"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

// AL 1.1.0 Annex 6.2 and, for the key chain, attach signatures under the
// network key below with the keys they lead to, computed with OpenSSL.
const (
	alAnnexEUI        = uint64(0xe0e1e2e3e4e5e6e7)
	alAnnexAppKey     = "a0a1a2a3a4a5a6a7a8a9aaabacadaeaf"
	alAnnexAttachCnt  = uint32(1234)
	alAnnexNonce      = "478b0088"
	alAnnexSign       = "f0f1f2f3"
	alAnnexSessionKey = "8e31cda1c4cc6e2ea14c32bd0907f468"
	alChainNetworkKey = "2b7e151628aed2a6abf7158809cf4f3c"
	alChainNonce1236  = "02721e10"
	alChainSign1236   = "bd830475"
	alChainKey1236    = "5dd0f8249ff8ef76e9deb68fe35fad93"
)

// memoryChain keeps one endpoint's forward secret key as the application_session_keys upsert does.
type memoryChain struct {
	reached *models.ApplicationSessionKey
	saves   int
	getErr  error
	saveErr error
}

func (c *memoryChain) Get(_ context.Context, _, _ int64) (*models.ApplicationSessionKey, error) {
	if c.getErr != nil {
		return nil, c.getErr
	}
	if c.reached == nil {
		return nil, storage.ErrNotFound
	}
	reached := *c.reached
	return &reached, nil
}

func (c *memoryChain) Save(_ context.Context, key *models.ApplicationSessionKey) error {
	if c.saveErr != nil {
		return c.saveErr
	}
	c.saves++
	saved := *key
	c.reached = &saved
	return nil
}

func alHex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	require.NoError(t, err)
	return b
}

// alEndpoint is the annex endpoint attached over the air at attachCnt with
// nonce and sign, and the network session key that attach began.
func alEndpoint(t *testing.T, attachCnt uint32, nonce, sign string) (*models.EndPoint, []byte) {
	t.Helper()
	endpoint := &models.EndPoint{
		ID: sessionKeyTestEndpoint, TenantID: sessionKeyTestTenant,
		NwkSnKey: alHex(t, alChainNetworkKey), AppKey: alHex(t, alAnnexAppKey),
		AttachCnt: &attachCnt, Nonce: alHex(t, nonce), Sign: alHex(t, sign),
	}
	binary.BigEndian.PutUint64(endpoint.EUI[:], alAnnexEUI)
	sessionKey, err := bssci.DeriveSessionKey(alAnnexEUI, endpoint.Nonce, endpoint.Sign, endpoint.NwkSnKey)
	require.NoError(t, err)
	return endpoint, sessionKey
}

func alUplink() *pkgblueprint.Uplink {
	return &pkgblueprint.Uplink{TenantID: sessionKeyTestTenant, EndpointID: sessionKeyTestEndpoint, EpEUI: alAnnexEUI, PacketCnt: 1}
}

func newApplicationKeySource(t *testing.T, endpoint *models.EndPoint, session *models.EndPointSession, chain *memoryChain) *ApplicationSessionKeySource {
	t.Helper()
	source, err := NewApplicationSessionKeySource(sessionKeyEndpoints{endpoint: endpoint}, sessionKeySessions{session: session}, chain)
	require.NoError(t, err)
	return source
}

func requireToken(t *testing.T, err error, token string) {
	t.Helper()
	var refused *pkgblueprint.DecodeError
	require.ErrorAs(t, err, &refused)
	assert.Equal(t, token, refused.Token)
}

func TestNewApplicationSessionKeySource_RefusesMissingCollaborators(t *testing.T) {
	_, err := NewApplicationSessionKeySource(nil, sessionKeySessions{}, &memoryChain{})
	assert.ErrorIs(t, err, errNilProvisioningReader)
	_, err = NewApplicationSessionKeySource(sessionKeyEndpoints{}, nil, &memoryChain{})
	assert.ErrorIs(t, err, errNilActiveSessionReader)
	_, err = NewApplicationSessionKeySource(sessionKeyEndpoints{}, sessionKeySessions{}, nil)
	assert.ErrorIs(t, err, errNilForwardSessionKeyStore)
}

func TestApplicationSession_PreAttachedUsesTheApplicationKey(t *testing.T) {
	endpoint, _ := alEndpoint(t, alAnnexAttachCnt, alAnnexNonce, alAnnexSign)
	for name, session := range map[string]*models.EndPointSession{
		"no session": nil,
	} {
		t.Run(name, func(t *testing.T) {
			source := newApplicationKeySource(t, endpoint, session, &memoryChain{})
			got, err := source.ApplicationSession(testutil.TestContext(), alUplink(), false)
			require.NoError(t, err)
			assert.Equal(t, endpoint.AppKey, got.Key)
			assert.Equal(t, applayer.KeyCheckValue(endpoint.AppKey), got.AppKeyCheck)
			assert.Equal(t, got.AppKeyCheck, got.SessionKeyCheck, "the session key of a pre-attached endpoint is its application key")

			_, err = source.ApplicationSession(testutil.TestContext(), alUplink(), true)
			requireToken(t, err, pkgblueprint.ErrForwardSecrecyNeedsAttach)
		})
	}
}

func TestApplicationSession_RefusesAnEndpointWithoutApplicationKey(t *testing.T) {
	endpoint, networkKey := alEndpoint(t, alAnnexAttachCnt, alAnnexNonce, alAnnexSign)
	endpoint.AppKey = nil
	for _, forwardSecret := range []bool{false, true} {
		_, err := newApplicationKeySource(t, endpoint, activeSession(networkKey), &memoryChain{}).
			ApplicationSession(testutil.TestContext(), alUplink(), forwardSecret)
		requireToken(t, err, pkgblueprint.ErrApplicationKeyMissing)
	}
}

func TestApplicationSession_OverTheAirDerivesTheAnnexKey(t *testing.T) {
	endpoint, networkKey := alEndpoint(t, alAnnexAttachCnt, alAnnexNonce, alAnnexSign)
	chain := &memoryChain{}
	source := newApplicationKeySource(t, endpoint, activeSession(networkKey), chain)

	got, err := source.ApplicationSession(testutil.TestContext(), alUplink(), false)
	require.NoError(t, err)
	assert.Equal(t, alAnnexSessionKey, hex.EncodeToString(got.Key))
	assert.Zero(t, chain.saves, "a static session key is derived, not kept")
	assert.Equal(t, applayer.KeyCheckValue(got.Key), got.SessionKeyCheck)
	assert.NotEqual(t, got.AppKeyCheck, got.SessionKeyCheck, "an over-the-air attach has a session key of its own")
}

// An edited network key does not end the over-the-air session: the endpoint
// keeps the application session key its attach derived until it attaches again.
func TestApplicationSession_OverTheAirSurvivesAnEditedNetworkKey(t *testing.T) {
	endpoint, networkKey := alEndpoint(t, alAnnexAttachCnt, alAnnexNonce, alAnnexSign)
	session := activeSession(networkKey)
	endpoint.NwkSnKey = alHex(t, "f1f2f3f4f5f6f7f8f9fafbfcfdfeff00")
	source := newApplicationKeySource(t, endpoint, session, &memoryChain{})

	got, err := source.ApplicationSession(testutil.TestContext(), alUplink(), false)
	require.NoError(t, err)
	assert.Equal(t, alAnnexSessionKey, hex.EncodeToString(got.Key))
}

func TestApplicationSession_RefusesANonceTheApplicationKeyDidNotSign(t *testing.T) {
	endpoint, networkKey := alEndpoint(t, alAnnexAttachCnt, "478b0089", alAnnexSign)
	for _, forwardSecret := range []bool{false, true} {
		chain := &memoryChain{}
		_, err := newApplicationKeySource(t, endpoint, activeSession(networkKey), chain).
			ApplicationSession(testutil.TestContext(), alUplink(), forwardSecret)
		requireToken(t, err, pkgblueprint.ErrAttachmentNonceMismatch)
		assert.Nil(t, chain.reached)
	}
}

func TestApplicationSession_ForwardSecrecyStartsTheChainAtTheFirstAttachment(t *testing.T) {
	endpoint, networkKey := alEndpoint(t, alAnnexAttachCnt, alAnnexNonce, alAnnexSign)
	chain := &memoryChain{}
	source := newApplicationKeySource(t, endpoint, activeSession(networkKey), chain)

	got, err := source.ApplicationSession(testutil.TestContext(), alUplink(), true)
	require.NoError(t, err)
	assert.Equal(t, alAnnexSessionKey, hex.EncodeToString(got.Key))
	assert.Equal(t, models.ApplicationSessionKey{
		EndpointID: sessionKeyTestEndpoint, TenantID: sessionKeyTestTenant,
		AppKeyCheck: applayer.KeyCheckValue(endpoint.AppKey), AttachCnt: alAnnexAttachCnt, SessionKey: got.Key,
	}, *chain.reached)

	again, err := source.ApplicationSession(testutil.TestContext(), alUplink(), true)
	require.NoError(t, err)
	assert.Equal(t, got.Key, again.Key)
	assert.Equal(t, 1, chain.saves, "the key reached is read back, not derived again")
}

func TestApplicationSession_ForwardSecrecyWalksMissedAttachments(t *testing.T) {
	endpoint, networkKey := alEndpoint(t, 1236, alChainNonce1236, alChainSign1236)
	appKeyCheck := applayer.KeyCheckValue(endpoint.AppKey)
	chain := &memoryChain{reached: &models.ApplicationSessionKey{
		EndpointID: sessionKeyTestEndpoint, TenantID: sessionKeyTestTenant, AppKeyCheck: appKeyCheck,
		AttachCnt: alAnnexAttachCnt, SessionKey: alHex(t, alAnnexSessionKey),
	}}

	got, err := newApplicationKeySource(t, endpoint, activeSession(networkKey), chain).
		ApplicationSession(testutil.TestContext(), alUplink(), true)
	require.NoError(t, err)
	assert.Equal(t, alChainKey1236, hex.EncodeToString(got.Key), "attach 1235 was signed with the network key")
	assert.Equal(t, uint32(1236), chain.reached.AttachCnt)
	assert.Equal(t, got.Key, chain.reached.SessionKey, "only the key reached is kept")
}

func TestApplicationSession_ForwardSecrecyRefusesAChainItCannotReach(t *testing.T) {
	tests := []struct {
		name                 string
		attachCnt, reachedAt uint32
	}{
		{"chain ahead of the attachment", alAnnexAttachCnt, alAnnexAttachCnt + 1},
		{"attachment too far ahead", 1 + applayer.MaxSessionKeySteps + 1, 1},
		{"attach counter wrapped at 24 bits", 3, 0xFFFFFE},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			endpoint, networkKey := alEndpoint(t, tt.attachCnt, alAnnexNonce, alAnnexSign)
			chain := &memoryChain{reached: &models.ApplicationSessionKey{AppKeyCheck: applayer.KeyCheckValue(endpoint.AppKey),
				AttachCnt: tt.reachedAt, SessionKey: alHex(t, alAnnexSessionKey)}}
			_, err := newApplicationKeySource(t, endpoint, activeSession(networkKey), chain).
				ApplicationSession(testutil.TestContext(), alUplink(), true)
			requireToken(t, err, pkgblueprint.ErrSessionKeyUnreachable)
			assert.Zero(t, chain.saves)
		})
	}
}

func TestApplicationSession_ForwardSecrecyRestartsForAnotherApplicationKey(t *testing.T) {
	endpoint, networkKey := alEndpoint(t, alAnnexAttachCnt, alAnnexNonce, alAnnexSign)
	chain := &memoryChain{reached: &models.ApplicationSessionKey{AppKeyCheck: make([]byte, 32), AttachCnt: 9000,
		SessionKey: make([]byte, 16)}}
	got, err := newApplicationKeySource(t, endpoint, activeSession(networkKey), chain).
		ApplicationSession(testutil.TestContext(), alUplink(), true)
	require.NoError(t, err)
	assert.Equal(t, alAnnexSessionKey, hex.EncodeToString(got.Key))
	assert.Equal(t, alAnnexAttachCnt, chain.reached.AttachCnt)
}

func TestApplicationSession_StoreFailures(t *testing.T) {
	endpoint, networkKey := alEndpoint(t, alAnnexAttachCnt, alAnnexNonce, alAnnexSign)
	tests := []struct {
		name      string
		endpoints EndpointProvisioningReader
		sessions  ActiveEndpointSessionReader
		chain     *memoryChain
		want      error
	}{
		{"provisioning", sessionKeyEndpoints{err: errSessionKeyTestStore}, sessionKeySessions{}, &memoryChain{}, errLoadEndpointProvisioning},
		{"endpoint gone", sessionKeyEndpoints{endpoint: &models.EndPoint{ID: 1}}, sessionKeySessions{}, &memoryChain{}, storage.ErrNotFound},
		{"session", sessionKeyEndpoints{endpoint: endpoint}, sessionKeySessions{err: errSessionKeyTestStore}, &memoryChain{}, errLoadEndpointSession},
		{"chain read", sessionKeyEndpoints{endpoint: endpoint}, sessionKeySessions{session: activeSession(networkKey)},
			&memoryChain{getErr: errSessionKeyTestStore}, errLoadForwardSessionKey},
		{"chain write", sessionKeyEndpoints{endpoint: endpoint}, sessionKeySessions{session: activeSession(networkKey)},
			&memoryChain{saveErr: errSessionKeyTestStore}, errSaveForwardSessionKey},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			source, err := NewApplicationSessionKeySource(tt.endpoints, tt.sessions, tt.chain)
			require.NoError(t, err)
			_, err = source.ApplicationSession(testutil.TestContext(), alUplink(), true)
			assert.ErrorIs(t, err, tt.want)
			var refused *pkgblueprint.DecodeError
			assert.NotErrorAs(t, err, &refused, "a store failure is no verdict on the payload")
		})
	}
}

type sessionKeyEndpoints struct {
	endpoint *models.EndPoint
	err      error
}

func (e sessionKeyEndpoints) GetByID(_ context.Context, id int64, tenantID int64) (*models.EndPoint, error) {
	if e.err != nil {
		return nil, e.err
	}
	if e.endpoint.ID != id || e.endpoint.TenantID != tenantID {
		return nil, storage.ErrNotFound
	}
	return e.endpoint, nil
}
