package testdevice

import (
	"encoding/hex"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	annexEUI        = uint64(0xe0e1e2e3e4e5e6e7)
	annexAppKey     = "a0a1a2a3a4a5a6a7a8a9aaabacadaeaf"
	annexSessionKey = "8e31cda1c4cc6e2ea14c32bd0907f468"
)

func unhex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	require.NoError(t, err)
	return b
}

func attached(t *testing.T) *Device {
	t.Helper()
	d := New(annexEUI, unhex(t, annexAppKey))
	d.Attach(1234, unhex(t, "f0f1f2f3"), false)
	return d
}

// RFC 4493 section 4 examples prove the CMAC the device is built on.
func TestCMAC_RFC4493(t *testing.T) {
	key := unhex(t, "2b7e151628aed2a6abf7158809cf4f3c")
	message := unhex(t, "6bc1bee22e409f96e93d7e117393172aae2d8a571e03ac9c9eb76fac45af8e5130c81c46a35ce411e5fbc1191a0a52eff69f2445df4f9b17ad2b417be66c3710")
	for length, want := range map[int]string{
		0:  "bb1d6929e95937287fa37d129b756746",
		16: "070a16b46b4d4144f79bdd9dd04a287c",
		40: "dfa66747de9ae63030ca32611497c827",
		64: "51f0bebf7e3b9d92fc49741779363cfe",
	} {
		assert.Equal(t, want, hex.EncodeToString(cmac(key, message[:length])), "length %d", length)
	}
}

// Application Layer Specification 1.1.0, annex 6.2.
func TestAnnex62_SessionKey(t *testing.T) {
	d := New(annexEUI, unhex(t, annexAppKey))
	assert.Equal(t, "478b0088", hex.EncodeToString(d.AttachmentNonce(1234)))
	d.Attach(1234, unhex(t, "f0f1f2f3"), false)
	assert.Equal(t, annexSessionKey, hex.EncodeToString(d.SessionKey()))
}

// Annex 6.4 for the confidentiality and authenticity payloads, uplink direction.
func TestAnnex64_UplinkPayloads(t *testing.T) {
	d := attached(t)
	plain := unhex(t, "abcdef")
	sealed, err := d.SealUplink(ModeConfidentiality, 0, plain)
	require.NoError(t, err)
	assert.Equal(t, "e4fcf8", hex.EncodeToString(sealed))
	sealed, err = d.SealUplink(ModeAuthenticity, 0, plain)
	require.NoError(t, err)
	assert.Equal(t, "e4fcf860e6cc92", hex.EncodeToString(sealed))
}

// The agnosticity answers and the forward secret chain were computed with
// OpenSSL over the formulas of Figures 6, 9 and 15; the specification has no annex vector for them.
func TestAgnosticityAndForwardSecrecyKnownAnswers(t *testing.T) {
	d := attached(t)
	plain := unhex(t, "abcdef0123456789aabbccddeeff001122")
	sealed, err := d.SealUplink(ModeAgnosticity, 0x102, plain)
	require.NoError(t, err)
	assert.Equal(t, "000102"+"c581a9f8450cc63cb8b114ea93feb20180"+"1db5ad48", hex.EncodeToString(sealed))
	sealed, err = d.SealUplink(ModeAgnosticity, 0x01000005, plain)
	require.NoError(t, err)
	assert.Equal(t, "000005"+"95f586cd72c249405cf63a1b24b426a3d6"+"41822535", hex.EncodeToString(sealed))

	assert.Equal(t, "a35a3fd6", hex.EncodeToString(attachedWithChain(t).AttachmentNonce(1235)))
	next := attachedWithChain(t)
	next.Attach(1235, unhex(t, "f700903c"), true)
	assert.Equal(t, "e7b2e555f195f1e24c72de5cf590061b", hex.EncodeToString(next.SessionKey()))
}

func attachedWithChain(t *testing.T) *Device {
	t.Helper()
	d := attached(t)
	d.chainKey = d.session
	return d
}

func TestOpenDownlink_VerifiesWhatItOpens(t *testing.T) {
	d := attached(t)
	// Built here by hand, with the downlink flags, from Figures 6, 9 and 12.
	cipherText := d.crypt(flagsDownlink, 9, []byte{1, 2, 3})
	sealed := append(append([]byte(nil), cipherText...), d.signature(flagsDownlink, 9, cipherText)...)

	opened, err := d.OpenDownlink(ModeAuthenticity, 9, sealed)
	require.NoError(t, err)
	assert.Equal(t, []byte{1, 2, 3}, opened)

	_, err = d.OpenDownlink(ModeAuthenticity, 10, sealed)
	assert.ErrorIs(t, err, ErrSignature, "bound to the packet counter of its window")
	sealed[0] ^= 1
	_, err = d.OpenDownlink(ModeAuthenticity, 9, sealed)
	assert.ErrorIs(t, err, ErrSignature)
	_, err = d.OpenDownlink(ModeAuthenticity, 9, []byte{1})
	assert.ErrorIs(t, err, ErrShort)
	_, err = d.OpenDownlink(0x99, 9, sealed)
	assert.ErrorIs(t, err, ErrMode)
}

func TestOpenDownlink_AcceptsOnlyAHigherApplicationCounter(t *testing.T) {
	d := attached(t)
	seal := func(counter uint32, data []byte) []byte {
		field := []byte{byte(counter >> 16), byte(counter >> 8), byte(counter)}
		signed := append(field, d.crypt(flagsDownlink, counter, data)...)
		return append(signed, d.signature(flagsDownlink, counter, signed)...)
	}
	for _, counter := range []uint32{0, 1, 0xFFFFFF, 0x1000000, 0x1000001} {
		opened, err := d.OpenDownlink(ModeAgnosticity, 0, seal(counter, []byte{byte(counter)}))
		require.NoError(t, err, "counter %#x", counter)
		assert.Equal(t, []byte{byte(counter)}, opened)
	}
	_, err := d.OpenDownlink(ModeAgnosticity, 0, seal(0x1000001, []byte{1}))
	assert.Error(t, err, "the same counter twice is refused: it wraps into the next epoch and fails to verify")
	_, err = d.OpenDownlink(ModeAgnosticity, 0, seal(5, []byte{1}))
	assert.Error(t, err, "a lower counter is refused")
}

func TestUnprotectedAndConfidentialModes(t *testing.T) {
	d := attached(t)
	opened, err := d.OpenDownlink(ModeNone, 0, []byte{7})
	require.NoError(t, err)
	assert.Equal(t, []byte{7}, opened)
	sealed := d.crypt(flagsDownlink, 3, []byte{7, 8})
	opened, err = d.OpenDownlink(ModeConfidentiality, 3, sealed)
	require.NoError(t, err)
	assert.Equal(t, []byte{7, 8}, opened)
}

func TestOpenDownlink_RebuildsTheCounterFromTheLastAcceptedOne(t *testing.T) {
	d := attached(t)
	d.HasAccepted(0x01FFFFFE)
	field := []byte{0xFF, 0xFF, 0xFF}
	signed := append(field, d.crypt(flagsDownlink, 0x01FFFFFF, []byte{9})...)
	signed = append(signed, d.signature(flagsDownlink, 0x01FFFFFF, append(field, d.crypt(flagsDownlink, 0x01FFFFFF, []byte{9})...))...)
	opened, err := d.OpenDownlink(ModeAgnosticity, 0, signed)
	require.NoError(t, err)
	assert.Equal(t, []byte{9}, opened)
}
