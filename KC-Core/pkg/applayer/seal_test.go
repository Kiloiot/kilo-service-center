package applayer

import (
	"bytes"
	"encoding/hex"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/blueprint"
	"github.com/Kiloiot/kilo-service-center/pkg/keycrypto"
)

func TestEveryProtectingModeHasASealer(t *testing.T) {
	for _, mode := range blueprint.CryptoModes() {
		sealer, found := SealerFor(mode.Mode)
		assert.Equal(t, mode.ProtectsSharedNetwork(), found, "mode %#x", uint8(mode.Mode))
		if mode.ProtectsSharedNetwork() {
			assert.NotNil(t, sealer, "mode %#x", uint8(mode.Mode))
		}
	}
}

// wrappedCounter needs more than the 24 bits a frame transmits.
const (
	wrappedCounter  = 0x01000005
	transmittedPart = uint32(5)
	firstCounter    = 1
)

func TestSizesFollowTheOverheadOfTheMode(t *testing.T) {
	key := unhex(t, annexSessionKey)
	for mode, want := range map[blueprint.CryptoMode]int{
		blueprint.CryptoModeAuthenticity:    196,
		blueprint.CryptoModeAuthenticityPFS: 196,
		blueprint.CryptoModeAgnosticity:     193,
		blueprint.CryptoModeAgnosticityPFS:  193,
	} {
		sealer, ok := SealerFor(mode)
		require.True(t, ok)
		assert.Equal(t, want, PlainLimit(mode.Describe()), "mode %#x", uint8(mode))

		sealed, err := sealer.Seal(SealInput{SessionKey: key, EpEUI: annexEUI, Counter: firstCounter, Data: make([]byte, want)})
		require.NoError(t, err)
		assert.Len(t, sealed, MaxDownlinkPayload, "the largest command fills the downlink exactly")

		_, err = sealer.Seal(SealInput{SessionKey: key, EpEUI: annexEUI, Counter: firstCounter, Data: make([]byte, want+1)})
		assert.ErrorIs(t, err, ErrPayloadTooLong, "mode %#x", uint8(mode))
	}
}

func TestSealedDownlinkOpensWithTheDownlinkVectors(t *testing.T) {
	key := unhex(t, annexSessionKey)
	plain := unhex(t, annexPlaintext)

	signedSealer, _ := SealerFor(blueprint.CryptoModeAuthenticity)
	sealed, err := signedSealer.Seal(SealInput{SessionKey: key, EpEUI: annexEUI, Counter: annexPacketCnt, Data: plain})
	require.NoError(t, err)
	assert.NotEqual(t, annexSignedPayload, hex.EncodeToString(sealed), "the uplink example is not valid for a downlink: the flags field differs")
	ciphertext, signature, err := SplitSigned(sealed)
	require.NoError(t, err)
	expected, err := DownlinkSignature(key, annexEUI, annexPacketCnt, ciphertext)
	require.NoError(t, err)
	assert.Equal(t, expected, signature)
	assert.ErrorIs(t, VerifyUplink(key, annexEUI, annexPacketCnt, signature, ciphertext), ErrSignatureMismatch)
	opened, err := CryptDownlink(key, annexEUI, annexPacketCnt, ciphertext)
	require.NoError(t, err)
	assert.Equal(t, plain, opened)

	countedSealer, _ := SealerFor(blueprint.CryptoModeAgnosticity)
	sealed, err = countedSealer.Seal(SealInput{SessionKey: key, EpEUI: annexEUI, Counter: wrappedCounter, Data: plain})
	require.NoError(t, err)
	fields, err := SplitCounted(sealed)
	require.NoError(t, err)
	assert.Equal(t, transmittedPart, fields.TransmittedCounter())
	expected, err = DownlinkSignature(key, annexEUI, wrappedCounter, fields.Counter, fields.Ciphertext)
	require.NoError(t, err)
	assert.Equal(t, expected, fields.Signature)
	truncated, err := DownlinkSignature(key, annexEUI, transmittedPart, fields.Counter, fields.Ciphertext)
	require.NoError(t, err)
	assert.NotEqual(t, truncated, fields.Signature, "the signature binds the full 32-bit counter")
}

func TestSealRefusesAShortKey(t *testing.T) {
	for _, mode := range []blueprint.CryptoMode{blueprint.CryptoModeAuthenticity, blueprint.CryptoModeAgnosticity} {
		sealer, _ := SealerFor(mode)
		_, err := sealer.Seal(SealInput{SessionKey: []byte{1}, EpEUI: annexEUI, Data: []byte{1}})
		assert.Error(t, err)
	}
}

const annexAppKeyOther = "a0a1a2a3a4a5a6a7a8a9aaabacadaeb0"

func TestCounterFingerprint_SurvivesAMasterKeyRotation(t *testing.T) {
	appKey := unhex(t, annexSessionKey)
	storedUnder := func(master byte) []byte {
		cipher, err := keycrypto.NewCipher(bytes.Repeat([]byte{master}, 32))
		require.NoError(t, err)
		stored, err := cipher.Encrypt(appKey)
		require.NoError(t, err)
		plain, err := cipher.Decrypt(stored)
		require.NoError(t, err)
		return CounterFingerprint(KeyCheckValue(plain), annexEUI)
	}
	assert.Equal(t, storedUnder(1), storedUnder(2), "re-encrypting the stored key under a new master key changes nothing")
}

func TestCounterFingerprint_DependsOnlyOnTheKeyAndTheEndpoint(t *testing.T) {
	key := unhex(t, annexSessionKey)
	first := CounterFingerprint(KeyCheckValue(key), annexEUI)
	assert.Len(t, first, 32)
	assert.Equal(t, first, CounterFingerprint(KeyCheckValue(append([]byte(nil), key...)), annexEUI))
	assert.NotEqual(t, first, CounterFingerprint(KeyCheckValue(key), annexEUI+1), "another endpoint with the same key counts on its own")
	assert.NotEqual(t, first, CounterFingerprint(KeyCheckValue(unhex(t, annexAppKeyOther)), annexEUI))
	assert.NotEqual(t, first, KeyCheckValue(key), "the label separates it from the key check value")
}
