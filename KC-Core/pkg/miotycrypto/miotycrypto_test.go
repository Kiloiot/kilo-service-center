package miotycrypto

import (
	"encoding/hex"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func unhex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	require.NoError(t, err)
	return b
}

// RFC 4493 section 4 examples; mioty keeps the 32 most significant bits.
func TestTruncatedCMAC_RFC4493(t *testing.T) {
	const key = "2b7e151628aed2a6abf7158809cf4f3c"
	const message = "6bc1bee22e409f96e93d7e117393172aae2d8a571e03ac9c9eb76fac45af8e51" +
		"30c81c46a35ce411e5fbc1191a0a52eff69f2445df4f9b17ad2b417be66c3710"
	tests := []struct {
		name   string
		length int
		tag    string
	}{
		{"empty message", 0, "bb1d6929e95937287fa37d129b756746"},
		{"one block", 16, "070a16b46b4d4144f79bdd9dd04a287c"},
		{"partial last block", 40, "dfa66747de9ae63030ca32611497c827"},
		{"four blocks", 64, "51f0bebf7e3b9d92fc49741779363cfe"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			msg := unhex(t, message)[:tc.length]
			whole, err := TruncatedCMAC(unhex(t, key), msg)
			require.NoError(t, err)
			assert.Equal(t, tc.tag[:2*SignatureSize], hex.EncodeToString(whole))

			third := tc.length / 3
			parts, err := TruncatedCMAC(unhex(t, key), msg[:third], msg[third:])
			require.NoError(t, err)
			assert.Equal(t, whole, parts, "the parts are one message")
		})
	}
}

// AL 1.1.0 Annex 6.2: the seed vector of the example attachment and its session key.
func TestSessionKey_AnnexSeed(t *testing.T) {
	key, err := SessionKey(unhex(t, "a0a1a2a3a4a5a6a7a8a9aaabacadaeaf"), 0xe0e1e2e3e4e5e6e7,
		unhex(t, "478b0088"), unhex(t, "f0f1f2f3"))
	require.NoError(t, err)
	assert.Equal(t, "8e31cda1c4cc6e2ea14c32bd0907f468", hex.EncodeToString(key))
}

func TestSizes(t *testing.T) {
	_, err := Block(make([]byte, KeySize-1))
	assert.ErrorIs(t, err, ErrKeySize)
	_, err = TruncatedCMAC(make([]byte, KeySize+1))
	assert.ErrorIs(t, err, ErrKeySize)
	_, err = SessionKey(make([]byte, KeySize), 1, make([]byte, NonceSize-1), make([]byte, SignatureSize))
	assert.ErrorIs(t, err, ErrNonceSize)
	_, err = SessionKey(make([]byte, KeySize), 1, make([]byte, NonceSize), make([]byte, SignatureSize+1))
	assert.ErrorIs(t, err, ErrSignatureSize)
}
