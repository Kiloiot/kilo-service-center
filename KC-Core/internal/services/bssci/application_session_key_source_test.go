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

type chainTx struct {
	after    *models.EndPoint
	chain    *memoryChain
	needsNew int
	dropped  int
	erased   int
	eraseErr error
	needsErr error
}

func (c *chainTx) GetEndpoint(context.Context, int64, int64) (*models.EndPoint, error) {
	return c.after, nil
}

func (c *chainTx) GetApplicationSessionKey(ctx context.Context, tenantID, endpointID int64) (*models.ApplicationSessionKey, error) {
	return c.chain.Get(ctx, tenantID, endpointID)
}

func (c *chainTx) SaveApplicationSessionKey(ctx context.Context, key *models.ApplicationSessionKey) error {
	return c.chain.Save(ctx, key)
}

func (c *chainTx) DeleteApplicationSessionKey(context.Context, int64, int64) error {
	c.dropped++
	c.chain.reached = nil
	return nil
}

func (c *chainTx) MarkApplicationKeyNeedsNew(context.Context, int64, int64) error {
	c.needsNew++
	return c.needsErr
}

func (c *chainTx) EraseApplicationKey(context.Context, int64, int64) error {
	c.erased++
	return c.eraseErr
}

var (
	rollingOnly = pkgblueprint.KeyUse{Known: true, Rolling: true}
	fixedOnly   = pkgblueprint.KeyUse{Known: true, Fixed: true}
	bothKinds   = pkgblueprint.KeyUse{Known: true, Rolling: true, Fixed: true}
)

func newActiveEndpoint(t *testing.T, attachCnt uint32, nonce, sign string) (*models.EndPoint, []byte) {
	t.Helper()
	endpoint, networkKey := alEndpoint(t, attachCnt, nonce, sign)
	endpoint.RulesStatus = models.RulesActive
	endpoint.ApplicationKeyStatus = models.ApplicationKeyReady
	return endpoint, networkKey
}

// formerOf is the endpoint as it stood before a join wrote its attachment.
func formerOf(after *models.EndPoint, attachCnt *uint32, nonce, sign []byte) *models.EndPoint {
	former := *after
	former.AttachCnt, former.Nonce, former.Sign = attachCnt, nonce, sign
	return &former
}

func TestApplicationSession_PreviousRulesReadKeepsTheChain(t *testing.T) {
	endpoint, networkKey := alEndpoint(t, alAnnexAttachCnt, alAnnexNonce, alAnnexSign)
	chain := &memoryChain{}
	source := newApplicationKeySource(t, endpoint, activeSession(networkKey), chain)

	got, err := source.ApplicationSession(testutil.TestContext(), alUplink(), true)
	require.NoError(t, err)
	assert.Equal(t, alAnnexSessionKey, hex.EncodeToString(got.Key))
	assert.Equal(t, 1, chain.saves)
	assert.Equal(t, alAnnexAttachCnt, chain.reached.AttachCnt)
}

func TestApplicationSession_NewRulesReadNeverMovesTheChain(t *testing.T) {
	endpoint, networkKey := newActiveEndpoint(t, alAnnexAttachCnt, alAnnexNonce, alAnnexSign)
	chain := &memoryChain{}
	source := newApplicationKeySource(t, endpoint, activeSession(networkKey), chain)

	got, err := source.ApplicationSession(testutil.TestContext(), alUplink(), true)
	require.NoError(t, err)
	assert.Equal(t, alAnnexSessionKey, hex.EncodeToString(got.Key))
	assert.Zero(t, chain.saves, "a read stores nothing")
}

func TestAdvance_AnEndpointThatNeverJoinedStartsFromTheOriginalKey(t *testing.T) {
	after, _ := newActiveEndpoint(t, alAnnexAttachCnt, alAnnexNonce, alAnnexSign)
	chain := &memoryChain{}
	tx := &chainTx{after: after, chain: chain}

	require.NoError(t, forwardKeyChain{}.advance(testutil.TestContext(), tx, formerOf(after, nil, nil, nil), pkgblueprint.KeyUse{}))

	assert.Equal(t, models.ApplicationSessionKey{
		EndpointID: sessionKeyTestEndpoint, TenantID: sessionKeyTestTenant,
		AppKeyCheck: applayer.KeyCheckValue(after.AppKey), AttachCnt: alAnnexAttachCnt, SessionKey: alHex(t, alAnnexSessionKey),
	}, *chain.reached)
	assert.Zero(t, tx.needsNew)
}

func TestAdvance_StepsFromTheKeyOfTheFormerAttachmentWithoutAChainRow(t *testing.T) {
	first, _ := newActiveEndpoint(t, alAnnexAttachCnt, alAnnexNonce, alAnnexSign)
	after, _ := newActiveEndpoint(t, 1236, alChainNonce1236, alChainSign1236)
	chain := &memoryChain{}
	tx := &chainTx{after: after, chain: chain}

	require.NoError(t, forwardKeyChain{}.advance(testutil.TestContext(), tx, formerOf(after, first.AttachCnt, first.Nonce, first.Sign), pkgblueprint.KeyUse{}))

	assert.Equal(t, alChainKey1236, hex.EncodeToString(chain.reached.SessionKey))
	assert.Equal(t, uint32(1236), chain.reached.AttachCnt)
}

func TestAdvance_WalksMissedJoinsFromTheChainRow(t *testing.T) {
	after, _ := newActiveEndpoint(t, 1236, alChainNonce1236, alChainSign1236)
	chain := &memoryChain{reached: &models.ApplicationSessionKey{
		EndpointID: sessionKeyTestEndpoint, TenantID: sessionKeyTestTenant, AppKeyCheck: applayer.KeyCheckValue(after.AppKey),
		AttachCnt: alAnnexAttachCnt, SessionKey: alHex(t, alAnnexSessionKey),
	}}
	former := *after
	cnt := alAnnexAttachCnt
	former.AttachCnt = &cnt

	require.NoError(t, forwardKeyChain{}.advance(testutil.TestContext(), &chainTx{after: after, chain: chain}, &former, pkgblueprint.KeyUse{}))

	assert.Equal(t, alChainKey1236, hex.EncodeToString(chain.reached.SessionKey))
}

func TestAdvance_ReadsTheReachedKeyAfterwards(t *testing.T) {
	after, networkKey := newActiveEndpoint(t, 1236, alChainNonce1236, alChainSign1236)
	chain := &memoryChain{reached: &models.ApplicationSessionKey{AppKeyCheck: applayer.KeyCheckValue(after.AppKey),
		AttachCnt: alAnnexAttachCnt, SessionKey: alHex(t, alAnnexSessionKey)}}
	cnt := alAnnexAttachCnt
	require.NoError(t, forwardKeyChain{}.advance(testutil.TestContext(), &chainTx{after: after, chain: chain}, formerOf(after, &cnt, nil, nil), pkgblueprint.KeyUse{}))

	got, err := newApplicationKeySource(t, after, activeSession(networkKey), chain).
		ApplicationSession(testutil.TestContext(), alUplink(), true)

	require.NoError(t, err)
	assert.Equal(t, alChainKey1236, hex.EncodeToString(got.Key))
	assert.Equal(t, 1, chain.saves, "only the join stored a key")
}

func TestAdvance_AStepThatCannotBeMadeNeverFailsTheJoin(t *testing.T) {
	after, _ := newActiveEndpoint(t, alAnnexAttachCnt, alAnnexNonce, alAnnexSign)
	chain := &memoryChain{reached: &models.ApplicationSessionKey{AppKeyCheck: applayer.KeyCheckValue(after.AppKey),
		AttachCnt: alAnnexAttachCnt + applayer.MaxSessionKeySteps + 1, SessionKey: alHex(t, alAnnexSessionKey)}}
	tx := &chainTx{after: after, chain: chain}

	require.NoError(t, forwardKeyChain{}.advance(testutil.TestContext(), tx, formerOf(after, nil, nil, nil), rollingOnly))

	assert.Equal(t, 1, tx.needsNew)
	assert.Zero(t, chain.saves, "the chain stays and never restarts from the original key")
	assert.Zero(t, tx.erased)
}

func TestAdvance_AnEndpointWithoutARollingFormatIsNeverMarkedAndLosesTheChain(t *testing.T) {
	for name, use := range map[string]pkgblueprint.KeyUse{"fixed formats only": fixedOnly, "definition unknown": {}} {
		t.Run(name, func(t *testing.T) {
			after, _ := newActiveEndpoint(t, alAnnexAttachCnt, alAnnexNonce, alAnnexSign)
			chain := &memoryChain{reached: &models.ApplicationSessionKey{AppKeyCheck: applayer.KeyCheckValue(after.AppKey),
				AttachCnt: alAnnexAttachCnt + applayer.MaxSessionKeySteps + 1, SessionKey: alHex(t, alAnnexSessionKey)}}
			tx := &chainTx{after: after, chain: chain}

			require.NoError(t, forwardKeyChain{}.advance(testutil.TestContext(), tx, formerOf(after, nil, nil, nil), use))

			assert.Zero(t, tx.needsNew, "its original key is still good")
			assert.Equal(t, 1, tx.dropped, "a chain that cannot be continued is dropped")
		})
	}
}

func TestAdvance_AnErasedKeyProvesARollingDeviceEvenWhenTheDefinitionIsUnreadable(t *testing.T) {
	after, _ := newActiveEndpoint(t, alAnnexAttachCnt, alAnnexNonce, alAnnexSign)
	former := formerOf(after, nil, nil, nil)
	former.AppKey = nil
	chain := &memoryChain{reached: &models.ApplicationSessionKey{AppKeyCheck: applayer.KeyCheckValue(after.AppKey),
		AttachCnt: alAnnexAttachCnt + applayer.MaxSessionKeySteps + 1, SessionKey: alHex(t, alAnnexSessionKey)}}
	tx := &chainTx{after: after, chain: chain}

	require.NoError(t, forwardKeyChain{}.advance(testutil.TestContext(), tx, former, pkgblueprint.KeyUse{}))

	assert.Equal(t, 1, tx.needsNew)
	assert.Zero(t, tx.dropped)
}

func TestApplicationSession_AFixedFormatAddedLaterFindsAnErasedKeyMissing(t *testing.T) {
	endpoint, networkKey := newActiveEndpoint(t, alAnnexAttachCnt, alAnnexNonce, alAnnexSign)
	chain := &memoryChain{reached: &models.ApplicationSessionKey{AppKeyCheck: applayer.KeyCheckValue(endpoint.AppKey),
		AttachCnt: alAnnexAttachCnt, SessionKey: alHex(t, alAnnexSessionKey)}}
	endpoint.AppKey = nil

	_, err := newApplicationKeySource(t, endpoint, activeSession(networkKey), chain).
		ApplicationSession(testutil.TestContext(), alUplink(), false)

	requireToken(t, err, pkgblueprint.ErrApplicationKeyMissing)
	assert.Zero(t, chain.saves, "no restart and no value")
}

func TestAdvance_StoreFailureFailsTheJoin(t *testing.T) {
	after, _ := newActiveEndpoint(t, alAnnexAttachCnt, alAnnexNonce, alAnnexSign)

	err := forwardKeyChain{}.advance(testutil.TestContext(),
		&chainTx{after: after, chain: &memoryChain{saveErr: errSessionKeyTestStore}}, formerOf(after, nil, nil, nil), pkgblueprint.KeyUse{})

	assert.ErrorIs(t, err, errSaveForwardSessionKey)
}

func TestAdvance_ErasesTheOriginalKeyOnlyWhenEveryFormatRolls(t *testing.T) {
	tests := []struct {
		name  string
		uses  pkgblueprint.KeyUse
		erase int
	}{
		{"rolling only", rollingOnly, 1},
		{"a fixed format too", bothKinds, 0},
		{"fixed only", fixedOnly, 0},
		{"definition unknown", pkgblueprint.KeyUse{}, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			after, _ := newActiveEndpoint(t, alAnnexAttachCnt, alAnnexNonce, alAnnexSign)
			tx := &chainTx{after: after, chain: &memoryChain{}}
			require.NoError(t, forwardKeyChain{}.advance(testutil.TestContext(), tx, formerOf(after, nil, nil, nil), tt.uses))
			assert.Equal(t, tt.erase, tx.erased)
			assert.NotNil(t, tx.chain.reached, "the chain moved either way")
		})
	}
}

func TestApplicationSession_NewRulesErasedKeyIsReadThroughTheChain(t *testing.T) {
	endpoint, networkKey := newActiveEndpoint(t, alAnnexAttachCnt, alAnnexNonce, alAnnexSign)
	chain := &memoryChain{reached: &models.ApplicationSessionKey{AppKeyCheck: applayer.KeyCheckValue(endpoint.AppKey),
		AttachCnt: alAnnexAttachCnt, SessionKey: alHex(t, alAnnexSessionKey)}}
	endpoint.AppKey = nil

	got, err := newApplicationKeySource(t, endpoint, activeSession(networkKey), chain).
		ApplicationSession(testutil.TestContext(), alUplink(), true)

	require.NoError(t, err)
	assert.Equal(t, alAnnexSessionKey, hex.EncodeToString(got.Key))
}

func TestApplicationSession_NewRulesNeedsNewKeyOpensNothing(t *testing.T) {
	endpoint, networkKey := newActiveEndpoint(t, alAnnexAttachCnt, alAnnexNonce, alAnnexSign)
	endpoint.ApplicationKeyStatus = models.ApplicationKeyNeedsNewKey

	_, err := newApplicationKeySource(t, endpoint, activeSession(networkKey), &memoryChain{}).
		ApplicationSession(testutil.TestContext(), alUplink(), true)

	requireToken(t, err, pkgblueprint.ErrSessionKeyUnreachable)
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
	assert.Equal(t, 1, chain.saves)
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
