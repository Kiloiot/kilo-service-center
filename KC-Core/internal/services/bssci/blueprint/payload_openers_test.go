package blueprint

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math"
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
	testSessionCheck = bytes.Repeat([]byte{0x6B}, 32)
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

// memoryCounters keeps one endpoint's counters as the application_packet_counters upsert does:
// stored is its application counter, network its network counter.
type memoryCounters struct {
	mu         sync.Mutex
	stored     *models.ApplicationPacketCounter
	network    *models.ApplicationPacketCounter
	getErr     error
	advanceErr error
	// beforeAdvance stores a concurrent reception's counter between the read and the write.
	beforeAdvance *models.ApplicationPacketCounter
}

func (c *memoryCounters) slot(kind models.PacketCounterKind) **models.ApplicationPacketCounter {
	if kind == models.PacketCounterNetwork {
		return &c.network
	}
	return &c.stored
}

func (c *memoryCounters) counterOf(kind models.PacketCounterKind) *models.ApplicationPacketCounter {
	c.mu.Lock()
	defer c.mu.Unlock()
	return *c.slot(kind)
}

func (c *memoryCounters) Get(_ context.Context, _, _ int64, kind models.PacketCounterKind) (*models.ApplicationPacketCounter, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.getErr != nil {
		return nil, c.getErr
	}
	stored := *c.slot(kind)
	if stored == nil {
		return nil, storage.ErrNotFound
	}
	copied := *stored
	return &copied, nil
}

func (c *memoryCounters) Advance(_ context.Context, counter *models.ApplicationPacketCounter) (bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.advanceErr != nil {
		return false, c.advanceErr
	}
	slot := c.slot(counter.Kind)
	if c.beforeAdvance != nil && c.beforeAdvance.Kind == counter.Kind {
		*slot, c.beforeAdvance = c.beforeAdvance, nil
	}
	if *slot != nil && bytes.Equal((*slot).KeyCheck, counter.KeyCheck) && (*slot).Counter >= counter.Counter {
		return false, nil
	}
	stored := *counter
	*slot = &stored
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
	return &recordedKeys{session: &pkgblueprint.ApplicationSession{Key: unhexTest(t, annexSessionKey), AppKeyCheck: testAppKeyCheck, SessionKeyCheck: testSessionCheck}}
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
				EndpointID: 70, TenantID: 7, Kind: models.PacketCounterApplication, KeyCheck: testAppKeyCheck, Counter: 0x102, PacketCnt: 40, RxTime: testRxTime,
			}, *counters.stored)

			another := decodeProtected(t, decoder, mode, countedFormat, countedFirstEpoch, annexUplink(40, testRxTime+testDupWindow.Nanoseconds()))
			assert.True(t, another.Success, "another base station's reception of the telegram: %s", another.ErrorDetail)

			assertRefused(t, decodeProtected(t, decoder, mode, countedFormat, countedFirstEpoch,
				annexUplink(40, testRxTime+testDupWindow.Nanoseconds()+1)), pkgblueprint.ErrApplicationCounterReplayed)
			assertRefused(t, decodeProtected(t, decoder, mode, countedFormat, countedFirstEpoch, annexUplink(41, testRxTime)),
				pkgblueprint.ErrApplicationCounterReplayed)
			assert.Equal(t, uint32(0x102), counters.stored.Counter)
		})
	}
}

func TestDecode_AgnosticityRecoversTheUpperCounterBits(t *testing.T) {
	counters := &memoryCounters{stored: &models.ApplicationPacketCounter{
		Kind: models.PacketCounterApplication, KeyCheck: testAppKeyCheck, Counter: 0x00FFFFF0, PacketCnt: 9, RxTime: testRxTime,
	}}
	decoder := newTestDecoder(t, annexKeys(t), counters)

	result := decodeProtected(t, decoder, 0x41, countedFormat, countedNextEpoch, annexUplink(10, testRxTime+1))
	require.True(t, result.Success, result.ErrorDetail)
	assert.Equal(t, uint64(0xabcdef01), result.DecodedData["a"])
	assert.Equal(t, uint32(0x01000005), counters.stored.Counter)

	assertRefused(t, decodeProtected(t, decoder, 0x41, countedFormat, countedFirstEpoch, annexUplink(11, testRxTime+2)),
		pkgblueprint.ErrApplicationCounterReplayed)
	assert.Equal(t, uint32(0x01000005), counters.stored.Counter, "a telegram of an earlier epoch is not accepted")
}

func TestDecode_AgnosticityRefusesADeviceThatRestartedItsApplicationCounter(t *testing.T) {
	counters := &memoryCounters{stored: &models.ApplicationPacketCounter{
		Kind: models.PacketCounterApplication, KeyCheck: testAppKeyCheck, Counter: 0x200, PacketCnt: 9, RxTime: testRxTime,
	}}
	decoder := newTestDecoder(t, annexKeys(t), counters)
	for _, mode := range []int{0x41, 0x51} {
		assertRefused(t, decodeProtected(t, decoder, mode, countedFormat, countedFirstEpoch, annexUplink(50, testRxTime+testDupWindow.Nanoseconds()+1)),
			pkgblueprint.ErrApplicationCounterReplayed)
	}
	assert.Equal(t, uint32(0x200), counters.stored.Counter)
}

func TestDecode_AgnosticityStartsOverForAnotherApplicationKey(t *testing.T) {
	counters := &memoryCounters{stored: &models.ApplicationPacketCounter{
		Kind: models.PacketCounterApplication, KeyCheck: bytes.Repeat([]byte{0x01}, 32), Counter: 0x00FFFFF0,
	}}
	result := decodeProtected(t, newTestDecoder(t, annexKeys(t), counters), 0x41, countedFormat, countedFirstEpoch, annexUplink(3, testRxTime))
	require.True(t, result.Success, result.ErrorDetail)
	assert.Equal(t, testAppKeyCheck, counters.stored.KeyCheck)
	assert.Equal(t, uint32(0x102), counters.stored.Counter)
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
	first := &models.ApplicationPacketCounter{Kind: models.PacketCounterApplication, KeyCheck: testAppKeyCheck, Counter: 0x102, PacketCnt: 40, RxTime: testRxTime}
	result := decodeProtected(t, newTestDecoder(t, annexKeys(t), &memoryCounters{beforeAdvance: first}),
		0x41, countedFormat, countedFirstEpoch, annexUplink(40, testRxTime+1))
	assert.True(t, result.Success, "the other reception of the same telegram counted first: %s", result.ErrorDetail)

	other := &models.ApplicationPacketCounter{Kind: models.PacketCounterApplication, KeyCheck: testAppKeyCheck, Counter: 0x102, PacketCnt: 39, RxTime: testRxTime}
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

func TestDecode_NetworkCounterModesRefuseAReplayedTelegram(t *testing.T) {
	cases := map[int]struct{ format, payload string }{
		0x01: {annexFormat, annexCiphertext},
		0x11: {annexFormat, annexSigned},
		0x21: {annexFormat, annexCiphertext},
		0x31: {annexFormat, annexSigned},
	}
	for mode, c := range cases {
		t.Run(strconv.Itoa(mode), func(t *testing.T) {
			decoder := newTestDecoder(t, annexKeys(t), &memoryCounters{})
			first := decodeProtected(t, decoder, mode, c.format, c.payload, annexUplink(0, testRxTime))
			require.True(t, first.Success, first.ErrorDetail)

			another := decodeProtected(t, decoder, mode, c.format, c.payload, annexUplink(0, testRxTime+testDupWindow.Nanoseconds()))
			assert.True(t, another.Success, "another base station's reception of the telegram: %s", another.ErrorDetail)

			assertRefused(t, decodeProtected(t, decoder, mode, c.format, c.payload,
				annexUplink(0, testRxTime+testDupWindow.Nanoseconds()+1)), pkgblueprint.ErrNetworkCounterReused)
		})
	}
}

func TestDecode_NetworkCounterModesAcceptACounterAheadAndKeepTheStateAfterARefusal(t *testing.T) {
	counters := &memoryCounters{}
	decoder := newTestDecoder(t, annexKeys(t), counters)
	require.True(t, decodeProtected(t, decoder, 0x01, annexFormat, annexCiphertext, annexUplink(5, testRxTime)).Success)
	require.True(t, decodeProtected(t, decoder, 0x01, annexFormat, annexCiphertext, annexUplink(6, testRxTime+1)).Success)

	before := *counters.counterOf(models.PacketCounterNetwork)
	assertRefused(t, decodeProtected(t, decoder, 0x01, annexFormat, annexCiphertext, annexUplink(5, testRxTime+2)),
		pkgblueprint.ErrNetworkCounterReused)
	assert.Equal(t, before, *counters.counterOf(models.PacketCounterNetwork))
	assert.Equal(t, uint32(6), before.Counter)
}

func attachedSession(t *testing.T, key []byte, sessionCheck byte) *recordedKeys {
	t.Helper()
	return &recordedKeys{session: &pkgblueprint.ApplicationSession{
		Key: key, AppKeyCheck: testAppKeyCheck, SessionKeyCheck: bytes.Repeat([]byte{sessionCheck}, 32),
	}}
}

func TestDecode_NetworkCounterRestartsWithANewOverTheAirSession(t *testing.T) {
	counters := &memoryCounters{}
	require.True(t, decodeProtected(t, newTestDecoder(t, annexKeys(t), counters), 0x01, annexFormat, annexCiphertext,
		annexUplink(900, testRxTime)).Success)

	reattached := attachedSession(t, unhexTest(t, annexSessionKey), 0x7C)
	result := decodeProtected(t, newTestDecoder(t, reattached, counters), 0x01, annexFormat, annexCiphertext,
		annexUplink(1, testRxTime+testDupWindow.Nanoseconds()+1))
	assert.True(t, result.Success, "the packet counter resets with an over-the-air attach: %s", result.ErrorDetail)
	assert.Equal(t, uint32(1), counters.counterOf(models.PacketCounterNetwork).Counter)
}

func TestDecode_ATelegramOfAnEarlierSessionIsRefusedAfterAReattach(t *testing.T) {
	counters := &memoryCounters{}
	require.True(t, decodeProtected(t, newTestDecoder(t, annexKeys(t), counters), 0x11, annexFormat, annexSigned,
		annexUplink(0, testRxTime)).Success)

	reattached := attachedSession(t, bytes.Repeat([]byte{0x33}, 16), 0x7C)
	assertRefused(t, decodeProtected(t, newTestDecoder(t, reattached, counters), 0x11, annexFormat, annexSigned,
		annexUplink(0, testRxTime+testDupWindow.Nanoseconds()+1)), pkgblueprint.ErrApplicationSignatureMismatch)
}

func TestDecode_APreAttachedEndpointNeverRestartsItsNetworkCounter(t *testing.T) {
	counters := &memoryCounters{}
	decoder := newTestDecoder(t, annexKeys(t), counters)
	require.True(t, decodeProtected(t, decoder, 0x01, annexFormat, annexCiphertext, annexUplink(9, testRxTime)).Success)
	assertRefused(t, decodeProtected(t, decoder, 0x01, annexFormat, annexCiphertext,
		annexUplink(3, testRxTime+testDupWindow.Nanoseconds()+1)), pkgblueprint.ErrNetworkCounterReused)
}

func TestDecode_AReprovisionedApplicationKeyRestartsTheApplicationCount(t *testing.T) {
	counters := &memoryCounters{}
	require.True(t, decodeProtected(t, newTestDecoder(t, annexKeys(t), counters), 0x41, countedFormat, countedFirstEpoch,
		annexUplink(40, testRxTime)).Success)
	other := &recordedKeys{session: &pkgblueprint.ApplicationSession{
		Key: unhexTest(t, annexSessionKey), AppKeyCheck: bytes.Repeat([]byte{0x01}, 32), SessionKeyCheck: testSessionCheck,
	}}
	result := decodeProtected(t, newTestDecoder(t, other, counters), 0x41, countedFormat, countedFirstEpoch,
		annexUplink(41, testRxTime+testDupWindow.Nanoseconds()+1))
	assert.True(t, result.Success, "another application key starts a new count: %s", result.ErrorDetail)
}

func TestDecode_NetworkCounterModesKeepTheirCountApartFromTheApplicationCount(t *testing.T) {
	counters := &memoryCounters{}
	decoder := newTestDecoder(t, annexKeys(t), counters)
	require.True(t, decodeProtected(t, decoder, 0x41, countedFormat, countedFirstEpoch, annexUplink(40, testRxTime)).Success)
	result := decodeProtected(t, decoder, 0x01, annexFormat, annexCiphertext, annexUplink(2, testRxTime+1))
	assert.True(t, result.Success, "the network counter is not the application counter: %s", result.ErrorDetail)
}

func TestDecode_NetworkCounterRaceWithAnotherReception(t *testing.T) {
	first := &models.ApplicationPacketCounter{
		Kind: models.PacketCounterNetwork, KeyCheck: testSessionCheck, Counter: 7, PacketCnt: 7, RxTime: testRxTime,
	}
	result := decodeProtected(t, newTestDecoder(t, annexKeys(t), &memoryCounters{beforeAdvance: first}),
		0x01, annexFormat, annexCiphertext, annexUplink(7, testRxTime+1))
	assert.True(t, result.Success, "the other reception of the same telegram counted first: %s", result.ErrorDetail)

	ahead := &models.ApplicationPacketCounter{
		Kind: models.PacketCounterNetwork, KeyCheck: testSessionCheck, Counter: 8, PacketCnt: 8, RxTime: testRxTime,
	}
	assertRefused(t, decodeProtected(t, newTestDecoder(t, annexKeys(t), &memoryCounters{beforeAdvance: ahead}),
		0x01, annexFormat, annexCiphertext, annexUplink(7, testRxTime+1)), pkgblueprint.ErrNetworkCounterReused)
}

func TestDecode_ARefusedSignatureDoesNotAdvanceTheNetworkCounter(t *testing.T) {
	counters := &memoryCounters{}
	assertRefused(t, decodeProtected(t, newTestDecoder(t, annexKeys(t), counters), 0x11, annexFormat, "e4fcf860e6cc93",
		annexUplink(4, testRxTime)), pkgblueprint.ErrApplicationSignatureMismatch)
	assert.Nil(t, counters.counterOf(models.PacketCounterNetwork))
}

func TestCounterLedger_ReceptionTimesAtTheEndsOfTheRangeAreNotOneTelegram(t *testing.T) {
	ledger := counterLedger{window: time.Minute}
	stored := &models.ApplicationPacketCounter{Counter: 7, PacketCnt: 7, RxTime: math.MinInt64}

	assert.False(t, ledger.sameTelegram(stored, 7, &pkgblueprint.Uplink{PacketCnt: 7, RxTime: math.MaxInt64}))
	assert.True(t, ledger.sameTelegram(stored, 7, &pkgblueprint.Uplink{PacketCnt: 7, RxTime: math.MinInt64 + time.Minute.Nanoseconds()}))
}

func TestCounterLedger_AWindowThatOverflowedToNegativeMatchesNoTelegram(t *testing.T) {
	ledger := counterLedger{window: -time.Second}
	stored := &models.ApplicationPacketCounter{Counter: 7, PacketCnt: 7, RxTime: 1_000}

	assert.False(t, ledger.sameTelegram(stored, 7, &pkgblueprint.Uplink{PacketCnt: 7, RxTime: 1_000}))
}
