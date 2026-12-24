package applayer

import (
	"encoding/hex"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/miotycrypto"
)

// Annex vectors of the MIOTY Application Layer Specification 1.1.0 (6.2, 6.4).
const (
	annexEUI           = uint64(0xe0e1e2e3e4e5e6e7)
	annexAppKey        = "a0a1a2a3a4a5a6a7a8a9aaabacadaeaf"
	annexAttachCnt     = uint32(1234)
	annexAttachSign    = "f0f1f2f3"
	annexNonceIV       = "e0e1e2e3e4e5e6e7ff10000004d2ffff"
	annexNonce         = "478b0088"
	annexSessionKey    = "8e31cda1c4cc6e2ea14c32bd0907f468"
	annexPacketCnt     = uint32(0)
	annexPlaintext     = "abcdef"
	annexCipherIV      = "e0e1e2e3e4e5e6e70010000000000000"
	annexCiphertext    = "e4fcf8"
	annexSignatureIV   = "e0e1e2e3e4e5e6e7001000000000ffff"
	annexSignature     = "60e6cc92"
	annexSignedPayload = "e4fcf860e6cc92"
	counterPlaintext   = "abcdef0123456789aabbccddeeff001122"
)

func unhex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	require.NoError(t, err)
	return b
}

func TestAnnex62_ApplicationSessionKey(t *testing.T) {
	appKey := unhex(t, annexAppKey)

	assert.Equal(t, annexNonceIV, hex.EncodeToString(
		miotycrypto.InitializationVector(annexEUI, nonceIVMarker, nonceIVFlags, annexAttachCnt, nonceIVTrailer)))

	nonce, err := AttachmentNonce(appKey, annexEUI, annexAttachCnt)
	require.NoError(t, err)
	assert.Equal(t, annexNonce, hex.EncodeToString(nonce))

	key, err := miotycrypto.SessionKey(appKey, annexEUI, nonce, unhex(t, annexAttachSign))
	require.NoError(t, err)
	assert.Equal(t, annexSessionKey, hex.EncodeToString(key))

	verified, err := OverTheAirSessionKey(appKey, annexEUI, annexAttachCnt, nonce, unhex(t, annexAttachSign))
	require.NoError(t, err)
	assert.Equal(t, annexSessionKey, hex.EncodeToString(verified))
}

func TestAnnex64_ApplicationLayerEncryption(t *testing.T) {
	key := unhex(t, annexSessionKey)

	assert.Equal(t, annexCipherIV, hex.EncodeToString(
		miotycrypto.InitializationVector(annexEUI, cipherIVMarker, uplinkFlags, annexPacketCnt, 0)))
	assert.Equal(t, annexSignatureIV, hex.EncodeToString(
		miotycrypto.InitializationVector(annexEUI, cipherIVMarker, uplinkFlags, annexPacketCnt, signatureBlockCounter)))

	ciphertext, err := CryptUplink(key, annexEUI, annexPacketCnt, unhex(t, annexPlaintext))
	require.NoError(t, err)
	assert.Equal(t, annexCiphertext, hex.EncodeToString(ciphertext), "confidentiality mode payload")

	signed, err := signature(uplinkFlags, key, annexEUI, annexPacketCnt, ciphertext)
	require.NoError(t, err)
	assert.Equal(t, annexSignature, hex.EncodeToString(signed))

	body, sig, err := SplitSigned(unhex(t, annexSignedPayload))
	require.NoError(t, err)
	assert.Equal(t, annexCiphertext, hex.EncodeToString(body))
	require.NoError(t, VerifyUplink(key, annexEUI, annexPacketCnt, sig, body), "authenticity mode payload")

	plaintext, err := CryptUplink(key, annexEUI, annexPacketCnt, body)
	require.NoError(t, err)
	assert.Equal(t, annexPlaintext, hex.EncodeToString(plaintext))
}

// Agnosticity mode has no annex vector; these were computed with OpenSSL
// (`openssl enc -aes-128-ctr`, `openssl mac -cipher AES-128-CBC CMAC`) over
// the Figure 6 and Figure 9 vectors carrying the application packet counter
// and the Figure 15 authentication vector IV || counter field || ciphertext.
func TestAgnosticityKnownAnswers(t *testing.T) {
	key := unhex(t, annexSessionKey)
	tests := []struct {
		name       string
		appCounter uint32
		payload    string
	}{
		{"first epoch", 0x00000102, "000102" + "c581a9f8450cc63cb8b114ea93feb20180" + "1db5ad48"},
		{"second epoch", 0x01000005, "000005" + "95f586cd72c249405cf63a1b24b426a3d6" + "41822535"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			fields, err := SplitCounted(unhex(t, tc.payload))
			require.NoError(t, err)
			assert.Equal(t, tc.appCounter&uint32(counterMask), fields.TransmittedCounter())

			require.NoError(t, VerifyUplink(key, annexEUI, tc.appCounter, fields.Signature, fields.Counter, fields.Ciphertext))
			plaintext, err := CryptUplink(key, annexEUI, tc.appCounter, fields.Ciphertext)
			require.NoError(t, err)
			assert.Equal(t, counterPlaintext, hex.EncodeToString(plaintext))

			assert.ErrorIs(t, VerifyUplink(key, annexEUI, tc.appCounter+1, fields.Signature, fields.Counter, fields.Ciphertext),
				ErrSignatureMismatch, "the signature binds the full 32-bit counter")
		})
	}
}

func TestForwardSessionKey(t *testing.T) {
	// Network attach signatures under 2b7e151628aed2a6abf7158809cf4f3c and the expected keys were computed with OpenSSL.
	signatures := func(attachCnt uint32) ([]byte, error) {
		known := map[uint32]string{1235: "f700903c", 1236: "bd830475"}
		sig, ok := known[attachCnt]
		if !ok {
			return nil, errors.New("no signature for this attach counter")
		}
		return hex.DecodeString(sig)
	}
	start := unhex(t, annexSessionKey)

	key, err := ForwardSessionKey(start, annexEUI, 1234, 1235, unhex(t, "a35a3fd6"), unhex(t, "f700903c"), signatures)
	require.NoError(t, err)
	assert.Equal(t, "e7b2e555f195f1e24c72de5cf590061b", hex.EncodeToString(key), "one attach counter ahead")

	key, err = ForwardSessionKey(start, annexEUI, 1234, 1236, unhex(t, "02721e10"), unhex(t, "bd830475"), signatures)
	require.NoError(t, err)
	assert.Equal(t, "5dd0f8249ff8ef76e9deb68fe35fad93", hex.EncodeToString(key), "a missed attachment is walked")

	_, err = ForwardSessionKey(start, annexEUI, 1234, 1236, unhex(t, "a35a3fd6"), unhex(t, "bd830475"), signatures)
	assert.ErrorIs(t, err, ErrNonceMismatch, "the nonce of the last attachment is verified")

	_, err = ForwardSessionKey(unhex(t, annexAppKey), annexEUI, 1234, 1235, unhex(t, "a35a3fd6"), unhex(t, "f700903c"), signatures)
	assert.ErrorIs(t, err, ErrNonceMismatch, "a chain from another key does not verify")
}

func TestForwardSessionKey_Bounds(t *testing.T) {
	never := func(uint32) ([]byte, error) { return nil, errors.New("not reached") }
	start := unhex(t, annexSessionKey)
	nonce, sign := unhex(t, annexNonce), unhex(t, annexAttachSign)

	_, err := ForwardSessionKey(start, annexEUI, 5, 5, nonce, sign, never)
	assert.ErrorIs(t, err, ErrAttachCounterOrder)
	_, err = ForwardSessionKey(start, annexEUI, 6, 5, nonce, sign, never)
	assert.ErrorIs(t, err, ErrAttachCounterOrder)
	_, err = ForwardSessionKey(start, annexEUI, 0, MaxSessionKeySteps+1, nonce, sign, never)
	assert.ErrorIs(t, err, ErrTooManySteps)
	_, err = ForwardSessionKey(start, annexEUI, 0, 2, nonce, sign, never)
	assert.Error(t, err, "a missing intermediate signature fails the derivation")
}

func TestOverTheAirSessionKey_RefusesAForeignNonce(t *testing.T) {
	_, err := OverTheAirSessionKey(unhex(t, annexAppKey), annexEUI, annexAttachCnt+1, unhex(t, annexNonce), unhex(t, annexAttachSign))
	assert.ErrorIs(t, err, ErrNonceMismatch)
	_, err = OverTheAirSessionKey(unhex(t, annexAppKey), annexEUI, annexAttachCnt, unhex(t, "478b00"), unhex(t, annexAttachSign))
	assert.ErrorIs(t, err, miotycrypto.ErrNonceSize)
}

func TestSizes(t *testing.T) {
	_, err := CryptUplink(unhex(t, "a0a1"), annexEUI, 0, nil)
	assert.ErrorIs(t, err, miotycrypto.ErrKeySize)
	_, err = CryptUplink(unhex(t, annexSessionKey), annexEUI, 0, make([]byte, signatureBlockCounter*16+1))
	assert.ErrorIs(t, err, ErrDataTooLong)
	assert.ErrorIs(t, VerifyUplink(unhex(t, annexSessionKey), annexEUI, 0, unhex(t, "60e6"), nil), miotycrypto.ErrSignatureSize)

	_, _, err = SplitSigned(unhex(t, "e4fcf8"))
	assert.ErrorIs(t, err, ErrPayloadTooShort)
	_, err = SplitCounted(unhex(t, "000102e4fcf8"))
	assert.ErrorIs(t, err, ErrPayloadTooShort)

	empty, err := SplitCounted(unhex(t, "00010260e6cc92"))
	require.NoError(t, err)
	assert.Empty(t, empty.Ciphertext, "a counter and a signature without application data is a valid layout")
}

func TestCounterRecovery(t *testing.T) {
	tests := []struct {
		name        string
		last        uint32
		transmitted uint32
		next        uint32
		nextOK      bool
		previous    uint32
		previousOK  bool
	}{
		{"advances within the epoch", 0x00000005, 0x000006, 0x00000006, true, 0, false},
		{"the same value is not next", 0x00000005, 0x000005, 0x01000005, true, 0x00000005, true},
		{"wraps the transmitted bits into the next epoch", 0x00FFFFFE, 0x000001, 0x01000001, true, 0x00000001, true},
		{"keeps the upper bits", 0x2A000010, 0x000011, 0x2A000011, true, 0x29000011, true},
		{"cannot advance past 32 bits", 0xFFFFFFF0, 0x000002, 0, false, 0xFF000002, true},
		{"reaches the last counter value", 0xFFFFFFFE, 0xFFFFFF, 0xFFFFFFFF, true, 0xFEFFFFFF, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			next, ok := NextCounter(tc.last, tc.transmitted)
			assert.Equal(t, tc.nextOK, ok)
			assert.Equal(t, tc.next, next)
			previous, ok := PreviousCounter(tc.last, tc.transmitted)
			assert.Equal(t, tc.previousOK, ok)
			assert.Equal(t, tc.previous, previous)
		})
	}
}

func TestKeyCheckValue(t *testing.T) {
	appKey, sessionKey := unhex(t, annexAppKey), unhex(t, annexSessionKey)
	assert.Equal(t, KeyCheckValue(appKey), KeyCheckValue(appKey))
	assert.NotEqual(t, KeyCheckValue(appKey), KeyCheckValue(sessionKey))
	assert.NotContains(t, hex.EncodeToString(KeyCheckValue(appKey)), annexAppKey)
}

func TestFirstCounter_StartsInTheFirstEpoch(t *testing.T) {
	assert.Equal(t, uint32(0), FirstCounter(0))
	assert.Equal(t, uint32(0x00ABCDEF), FirstCounter(0x00ABCDEF))
	assert.Equal(t, uint32(0x00FFFFFF), FirstCounter(0xFFFFFFFF), "only the transmitted 24 bits count")
}
