package blueprint

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/applayer"
	pkgblueprint "github.com/Kiloiot/kilo-service-center/KC-Core/pkg/blueprint"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/logger"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/testutil"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

// Vectors of AL 1.1.0 Annex 6.4 and, for the agnosticity modes, computed with OpenSSL under the same key.
const (
	annexEUI          = uint64(0xe0e1e2e3e4e5e6e7)
	annexSessionKey   = "8e31cda1c4cc6e2ea14c32bd0907f468"
	annexCiphertext   = "e4fcf8"
	annexSigned       = "e4fcf860e6cc92"
	countedFirstEpoch = "000102" + "c581a9f8450cc63cb8b114ea93feb20180" + "1db5ad48"
	countedNextEpoch  = "000005" + "95f586cd72c249405cf63a1b24b426a3d6" + "41822535"
	testDupWindow     = 2 * time.Second
	testRxTime        = int64(1_700_000_000_000_000_000)
)

var (
	errTestStoreDown = errors.New("store down")
	testAppKeyCheck  = bytes.Repeat([]byte{0x5A}, 32)
)

// annexFormat reads the 3-byte annex plaintext abcdef.
const annexFormat = `"payload":[{"name":"a","size":8,"type":"uint"},{"name":"b","size":16,"type":"uint"}]`

// countedFormat reads the 17-byte plaintext abcdef0123456789aabbccddeeff001122.
const countedFormat = `"payload":[{"name":"a","size":32,"type":"uint"},{"name":"b","size":104,"type":"bytes"}]`

type recordedKeys struct {
	session       *pkgblueprint.ApplicationSession
	err           error
	forwardSecret []bool
}

func (k *recordedKeys) ApplicationSession(_ context.Context, _ *pkgblueprint.Uplink, forwardSecret bool) (*pkgblueprint.ApplicationSession, error) {
	k.forwardSecret = append(k.forwardSecret, forwardSecret)
	if k.err != nil {
		return nil, k.err
	}
	return k.session, nil
}

// memoryCounters keeps one endpoint's counter as the application_packet_counters upsert does.
type memoryCounters struct {
	mu         sync.Mutex
	stored     *models.ApplicationPacketCounter
	getErr     error
	advanceErr error
	// beforeAdvance stores a concurrent reception's counter between the read and the write.
	beforeAdvance *models.ApplicationPacketCounter
}

func (c *memoryCounters) Get(_ context.Context, _, _ int64) (*models.ApplicationPacketCounter, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.getErr != nil {
		return nil, c.getErr
	}
	if c.stored == nil {
		return nil, storage.ErrNotFound
	}
	stored := *c.stored
	return &stored, nil
}

func (c *memoryCounters) Advance(_ context.Context, counter *models.ApplicationPacketCounter) (bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.advanceErr != nil {
		return false, c.advanceErr
	}
	if c.beforeAdvance != nil {
		c.stored, c.beforeAdvance = c.beforeAdvance, nil
	}
	if c.stored != nil && bytes.Equal(c.stored.AppKeyCheck, counter.AppKeyCheck) && c.stored.AppPacketCnt >= counter.AppPacketCnt {
		return false, nil
	}
	stored := *counter
	c.stored = &stored
	return true, nil
}

func unhexTest(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	require.NoError(t, err)
	return b
}

func annexKeys(t *testing.T) *recordedKeys {
	t.Helper()
	return &recordedKeys{session: &pkgblueprint.ApplicationSession{Key: unhexTest(t, annexSessionKey), AppKeyCheck: testAppKeyCheck}}
}

func newTestDecoder(t *testing.T, keys ApplicationSessionKeys, counters ApplicationPacketCounters) *DecoderService {
	t.Helper()
	decoder, err := NewDecoderService(logger.NewNop(), ApplicationLayer{Keys: keys, Counters: counters, DuplicateWindow: testDupWindow})
	require.NoError(t, err)
	return decoder
}

func annexUplink(packetCnt uint32, rxTime int64) *pkgblueprint.Uplink {
	return &pkgblueprint.Uplink{TenantID: 7, EndpointID: 70, EpEUI: annexEUI, PacketCnt: packetCnt, RxTime: rxTime}
}

func cryptoSpec(mode int, format string) json.RawMessage {
	return json.RawMessage(`{"version":"1.0","typeEui":"70ABC5C1F000A123","uplink":[{"id":0,"crypto":` +
		strconv.Itoa(mode) + `,` + format + `}]}`)
}

func decodeProtected(t *testing.T, decoder *DecoderService, mode int, format, payload string, uplink *pkgblueprint.Uplink) *pkgblueprint.DecodeResult {
	t.Helper()
	result, err := decoder.Decode(testutil.TestContext(), &models.Blueprint{SpecJSON: cryptoSpec(mode, format)},
		unhexTest(t, payload), 0, nil, uplink)
	require.NoError(t, err)
	return result
}

func assertRefused(t *testing.T, result *pkgblueprint.DecodeResult, token string) {
	t.Helper()
	assert.False(t, result.Success)
	assert.Equal(t, token, result.ErrorCode, result.ErrorDetail)
	assert.Nil(t, result.DecodedData, "a refused payload yields no values")
}

func TestPayloadOpeners_CoverEveryCryptoModeTheBlueprintAccepts(t *testing.T) {
	openers := newPayloadOpeners(ApplicationLayer{Keys: &recordedKeys{}, Counters: &memoryCounters{}})
	accepted := 0
	for value := 0; value <= 0xFF; value++ {
		format := pkgblueprint.PayloadFormat{Crypto: strconv.Itoa(value)}
		mode, err := format.CryptoMode()
		if err != nil {
			continue
		}
		accepted++
		assert.Contains(t, openers, mode, "crypto mode 0x%02X", value)
	}
	assert.Len(t, openers, accepted, "every opener belongs to a mode the blueprint accepts")
}

func TestNewDecoderService_RefusesAMissingApplicationLayer(t *testing.T) {
	_, err := NewDecoderService(logger.NewNop(), ApplicationLayer{Counters: &memoryCounters{}})
	assert.ErrorIs(t, err, errNilApplicationLayer)
	_, err = NewDecoderService(logger.NewNop(), ApplicationLayer{Keys: &recordedKeys{}})
	assert.ErrorIs(t, err, errNilApplicationLayer)
}

func TestDecode_ConfidentialityModesDecryptTheAnnexCiphertext(t *testing.T) {
	for mode, forwardSecret := range map[int]bool{0x01: false, 0x21: true} {
		t.Run(strconv.Itoa(mode), func(t *testing.T) {
			keys := annexKeys(t)
			result := decodeProtected(t, newTestDecoder(t, keys, &memoryCounters{}), mode, annexFormat, annexCiphertext, annexUplink(0, testRxTime))
			require.True(t, result.Success, result.ErrorDetail)
			assert.Equal(t, map[string]interface{}{"a": uint64(0xab), "b": uint64(0xcdef)}, result.DecodedData)
			assert.Equal(t, []bool{forwardSecret}, keys.forwardSecret)
		})
	}
}

func TestDecode_AuthenticityModesVerifyTheAnnexSignature(t *testing.T) {
	for mode, forwardSecret := range map[int]bool{0x11: false, 0x31: true} {
		t.Run(strconv.Itoa(mode), func(t *testing.T) {
			keys := annexKeys(t)
			decoder := newTestDecoder(t, keys, &memoryCounters{})
			result := decodeProtected(t, decoder, mode, annexFormat, annexSigned, annexUplink(0, testRxTime))
			require.True(t, result.Success, result.ErrorDetail)
			assert.Equal(t, map[string]interface{}{"a": uint64(0xab), "b": uint64(0xcdef)}, result.DecodedData)
			assert.Equal(t, []bool{forwardSecret}, keys.forwardSecret)

			assertRefused(t, decodeProtected(t, decoder, mode, annexFormat, "e4fcf860e6cc93", annexUplink(0, testRxTime)),
				pkgblueprint.ErrApplicationSignatureMismatch)
			assertRefused(t, decodeProtected(t, decoder, mode, annexFormat, annexSigned, annexUplink(1, testRxTime)),
				pkgblueprint.ErrApplicationSignatureMismatch)
			assertRefused(t, decodeProtected(t, decoder, mode, annexFormat, "e4fcf8", annexUplink(0, testRxTime)),
				pkgblueprint.ErrPayloadTooShort)
		})
	}
}

func TestDecode_AgnosticityAcceptsEachCounterOnce(t *testing.T) {
	for mode, forwardSecret := range map[int]bool{0x41: false, 0x51: true} {
		t.Run(strconv.Itoa(mode), func(t *testing.T) {
			keys := annexKeys(t)
			counters := &memoryCounters{}
			decoder := newTestDecoder(t, keys, counters)

			result := decodeProtected(t, decoder, mode, countedFormat, countedFirstEpoch, annexUplink(40, testRxTime))
			require.True(t, result.Success, result.ErrorDetail)
			assert.Equal(t, uint64(0xabcdef01), result.DecodedData["a"])
			assert.Equal(t, unhexTest(t, "23456789aabbccddeeff001122"), result.DecodedData["b"])
			assert.Equal(t, forwardSecret, keys.forwardSecret[0])
			assert.Equal(t, models.ApplicationPacketCounter{
				EndpointID: 70, TenantID: 7, AppKeyCheck: testAppKeyCheck, AppPacketCnt: 0x102, PacketCnt: 40, RxTime: testRxTime,
			}, *counters.stored)

			another := decodeProtected(t, decoder, mode, countedFormat, countedFirstEpoch, annexUplink(40, testRxTime+testDupWindow.Nanoseconds()))
			assert.True(t, another.Success, "another base station's reception of the telegram: %s", another.ErrorDetail)

			assertRefused(t, decodeProtected(t, decoder, mode, countedFormat, countedFirstEpoch,
				annexUplink(40, testRxTime+testDupWindow.Nanoseconds()+1)), pkgblueprint.ErrApplicationCounterReplayed)
			assertRefused(t, decodeProtected(t, decoder, mode, countedFormat, countedFirstEpoch, annexUplink(41, testRxTime)),
				pkgblueprint.ErrApplicationCounterReplayed)
			assert.Equal(t, uint32(0x102), counters.stored.AppPacketCnt)
		})
	}
}

func TestDecode_AgnosticityRecoversTheUpperCounterBits(t *testing.T) {
	counters := &memoryCounters{stored: &models.ApplicationPacketCounter{
		AppKeyCheck: testAppKeyCheck, AppPacketCnt: 0x00FFFFF0, PacketCnt: 9, RxTime: testRxTime,
	}}
	decoder := newTestDecoder(t, annexKeys(t), counters)

	result := decodeProtected(t, decoder, 0x41, countedFormat, countedNextEpoch, annexUplink(10, testRxTime+1))
	require.True(t, result.Success, result.ErrorDetail)
	assert.Equal(t, uint64(0xabcdef01), result.DecodedData["a"])
	assert.Equal(t, uint32(0x01000005), counters.stored.AppPacketCnt)

	assertRefused(t, decodeProtected(t, decoder, 0x41, countedFormat, countedFirstEpoch, annexUplink(11, testRxTime+2)),
		pkgblueprint.ErrApplicationCounterReplayed)
	assert.Equal(t, uint32(0x01000005), counters.stored.AppPacketCnt, "a telegram of an earlier epoch is not accepted")
}

func TestDecode_AgnosticityStartsOverForAnotherApplicationKey(t *testing.T) {
	counters := &memoryCounters{stored: &models.ApplicationPacketCounter{
		AppKeyCheck: bytes.Repeat([]byte{0x01}, 32), AppPacketCnt: 0x00FFFFF0,
	}}
	result := decodeProtected(t, newTestDecoder(t, annexKeys(t), counters), 0x41, countedFormat, countedFirstEpoch, annexUplink(3, testRxTime))
	require.True(t, result.Success, result.ErrorDetail)
	assert.Equal(t, testAppKeyCheck, counters.stored.AppKeyCheck)
	assert.Equal(t, uint32(0x102), counters.stored.AppPacketCnt)
}

func TestDecode_AgnosticityRefusesATamperedPayloadWithoutCountingIt(t *testing.T) {
	counters := &memoryCounters{}
	decoder := newTestDecoder(t, annexKeys(t), counters)
	tampered := countedFirstEpoch[:len(countedFirstEpoch)-2] + "49"
	assertRefused(t, decodeProtected(t, decoder, 0x41, countedFormat, tampered, annexUplink(1, testRxTime)),
		pkgblueprint.ErrApplicationSignatureMismatch)
	assert.Nil(t, counters.stored)
	assertRefused(t, decodeProtected(t, decoder, 0x41, countedFormat, "0001021db5ad", annexUplink(1, testRxTime)),
		pkgblueprint.ErrPayloadTooShort)
}

func TestDecode_AgnosticityRaceWithAnotherReception(t *testing.T) {
	first := &models.ApplicationPacketCounter{AppKeyCheck: testAppKeyCheck, AppPacketCnt: 0x102, PacketCnt: 40, RxTime: testRxTime}
	result := decodeProtected(t, newTestDecoder(t, annexKeys(t), &memoryCounters{beforeAdvance: first}),
		0x41, countedFormat, countedFirstEpoch, annexUplink(40, testRxTime+1))
	assert.True(t, result.Success, "the other reception of the same telegram counted first: %s", result.ErrorDetail)

	other := &models.ApplicationPacketCounter{AppKeyCheck: testAppKeyCheck, AppPacketCnt: 0x102, PacketCnt: 39, RxTime: testRxTime}
	assertRefused(t, decodeProtected(t, newTestDecoder(t, annexKeys(t), &memoryCounters{beforeAdvance: other}),
		0x41, countedFormat, countedFirstEpoch, annexUplink(40, testRxTime+1)), pkgblueprint.ErrApplicationCounterReplayed)
}

func TestDecode_APreviewDoesNotOpenAProtectedPayload(t *testing.T) {
	keys := annexKeys(t)
	decoder := newTestDecoder(t, keys, &memoryCounters{})
	for _, mode := range []int{0x01, 0x11, 0x21, 0x31, 0x41, 0x51} {
		result := decodeProtected(t, decoder, mode, annexFormat, annexSigned, nil)
		assertRefused(t, result, pkgblueprint.ErrApplicationKeyMissing)
	}
	assert.Empty(t, keys.forwardSecret, "a preview asks for no key")

	plain := decodeProtected(t, decoder, 0, annexFormat, "abcdef", nil)
	require.True(t, plain.Success, plain.ErrorDetail)
}

func TestDecode_KeyRefusalsAndUnavailableState(t *testing.T) {
	missing := &recordedKeys{err: &pkgblueprint.DecodeError{Token: pkgblueprint.ErrApplicationKeyMissing, Detail: "none"}}
	assertRefused(t, decodeProtected(t, newTestDecoder(t, missing, &memoryCounters{}), 0x11, annexFormat, annexSigned,
		annexUplink(0, testRxTime)), pkgblueprint.ErrApplicationKeyMissing)

	for name, decoder := range map[string]*DecoderService{
		"keys":     newTestDecoder(t, &recordedKeys{err: errTestStoreDown}, &memoryCounters{}),
		"counter":  newTestDecoder(t, annexKeys(t), &memoryCounters{getErr: errTestStoreDown}),
		"recorder": newTestDecoder(t, annexKeys(t), &memoryCounters{advanceErr: errTestStoreDown}),
	} {
		t.Run(name, func(t *testing.T) {
			result, err := decoder.Decode(testutil.TestContext(), &models.Blueprint{SpecJSON: cryptoSpec(0x41, countedFormat)},
				unhexTest(t, countedFirstEpoch), 0, nil, annexUplink(1, testRxTime))
			assert.Nil(t, result)
			assert.ErrorIs(t, err, errApplicationLayerUnavailable)
			assert.ErrorIs(t, err, errTestStoreDown)
		})
	}
}

func TestDecode_AnInvalidFormatTouchesNoApplicationLayerState(t *testing.T) {
	keys := annexKeys(t)
	counters := &memoryCounters{}
	format := `"payload":[{"name":"a","size":8,"type":"uint","func":"$+"}]`
	result := decodeProtected(t, newTestDecoder(t, keys, counters), 0x41, format, countedFirstEpoch, annexUplink(1, testRxTime))
	assert.False(t, result.Success)
	assert.Empty(t, keys.forwardSecret)
	assert.Nil(t, counters.stored)
}

func TestRefusal_LeavesOtherErrorsAlone(t *testing.T) {
	assert.NoError(t, refusal(nil))
	assert.Same(t, errTestStoreDown, refusal(errTestStoreDown))
	var refused *pkgblueprint.DecodeError
	require.ErrorAs(t, refusal(applayer.ErrSignatureMismatch), &refused)
	assert.Equal(t, pkgblueprint.ErrApplicationSignatureMismatch, refused.Token)
}
