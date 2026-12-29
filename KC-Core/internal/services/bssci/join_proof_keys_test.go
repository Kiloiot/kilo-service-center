package bssciservices

import (
	"context"
	"encoding/hex"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/applayer"
	pkgblueprint "github.com/Kiloiot/kilo-service-center/KC-Core/pkg/blueprint"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/bssci"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/testutil"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

type chainWrites struct {
	joined *models.EndPoint
	chain  *memoryChain
	saved  *models.ApplicationSessionKey
	saves  int
}

func (c *chainWrites) GetEndpoint(context.Context, int64, int64) (*models.EndPoint, error) {
	joined := *c.joined
	return &joined, nil
}

func (c *chainWrites) GetApplicationSessionKey(ctx context.Context, tenantID, endpointID int64) (*models.ApplicationSessionKey, error) {
	return c.chain.Get(ctx, tenantID, endpointID)
}

func (c *chainWrites) SaveApplicationSessionKey(_ context.Context, key *models.ApplicationSessionKey) error {
	c.saved = key
	c.saves++
	return nil
}
func (c *chainWrites) DeleteApplicationSessionKey(context.Context, int64, int64) error { return nil }
func (c *chainWrites) MarkApplicationKeyNeedsNew(context.Context, int64, int64) error  { return nil }
func (c *chainWrites) EraseApplicationKey(context.Context, int64, int64) error         { return nil }

func joinOf(t *testing.T, attachCnt uint32, nonce, sign string) joinProof {
	t.Helper()
	cnt := int64(attachCnt)
	return joinProof{record: bssci.AttachSessionRecord{
		AttachCnt: attachCnt, EndpointUpdates: models.EndpointAttachmentStateParams{AttachCnt: &cnt, Nonce: alHex(t, nonce), Sign: alHex(t, sign)},
	}}
}

// The key a reading is checked under before the join completes is the key the completion writes.
func TestJoinedKeySource_GivesTheKeyTheCompletionWrites(t *testing.T) {
	for name, withChain := range map[string]bool{"chain not started": false, "chain at the present attachment": true} {
		t.Run(name, func(t *testing.T) {
			former, _ := alEndpoint(t, alAnnexAttachCnt, alAnnexNonce, alAnnexSign)
			former.ApplicationKeyStatus = models.ApplicationKeyReady
			var reached *models.ApplicationSessionKey
			if withChain {
				reached = &models.ApplicationSessionKey{
					TenantID: sessionKeyTestTenant, EndpointID: sessionKeyTestEndpoint, AttachCnt: alAnnexAttachCnt,
					AppKeyCheck: applayer.KeyCheckValue(former.AppKey), SessionKey: alHex(t, alAnnexSessionKey),
				}
			}
			proof := joinOf(t, 1236, alChainNonce1236, alChainSign1236)
			chain := &memoryChain{reached: reached}
			source, err := NewJoinedKeySource(sessionKeyEndpoints{endpoint: former}, chain)
			require.NoError(t, err)

			session, err := source.ApplicationSession(withJoinProof(testutil.TestContext(), proof), alUplink(), true)

			require.NoError(t, err)
			writes := &chainWrites{joined: joinedEndpoint(former, proof), chain: chain}
			require.NoError(t, forwardKeyChain{}.advance(testutil.TestContext(), writes, former, pkgblueprint.KeyUse{}))
			require.NotNil(t, writes.saved)
			assert.Equal(t, 1, writes.saves, "the completion takes exactly one step")
			assert.Equal(t, hex.EncodeToString(writes.saved.SessionKey), hex.EncodeToString(session.Key))
			assert.Equal(t, alChainKey1236, hex.EncodeToString(session.Key))
			assert.Zero(t, chain.saves, "the check writes nothing")
		})
	}
}

func TestJoinedKeySource_WithoutAJoinReadsNothing(t *testing.T) {
	former, _ := alEndpoint(t, alAnnexAttachCnt, alAnnexNonce, alAnnexSign)
	source, err := NewJoinedKeySource(sessionKeyEndpoints{endpoint: former}, &memoryChain{})
	require.NoError(t, err)

	_, err = source.ApplicationSession(testutil.TestContext(), alUplink(), true)

	assert.ErrorIs(t, err, errNoJoinProof)
}

func TestJoinedKeySource_AnEndpointWithoutAnyKeyHasNoSessionKey(t *testing.T) {
	former, _ := alEndpoint(t, alAnnexAttachCnt, alAnnexNonce, alAnnexSign)
	former.AppKey = nil
	source, err := NewJoinedKeySource(sessionKeyEndpoints{endpoint: former}, &memoryChain{})
	require.NoError(t, err)

	_, err = source.ApplicationSession(withJoinProof(testutil.TestContext(), joinOf(t, 1236, alChainNonce1236, alChainSign1236)), alUplink(), true)

	assert.Error(t, err)
}
