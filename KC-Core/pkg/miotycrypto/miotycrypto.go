// Package miotycrypto holds the block cipher steps the mioty network layer
// (radio specification §3.7.1.3) and application layer (AL 1.1.0 §3) share:
// both sign 16-byte initialization vectors of one layout with a truncated
// AES128-CMAC and derive session keys from one seed vector layout.
package miotycrypto

import (
	"crypto/aes"
	"crypto/cipher"
	"encoding/binary"
	"errors"

	"github.com/aead/cmac"
)

// Field sizes of the shared vectors.
const (
	KeySize       = 16
	NonceSize     = 4
	SignatureSize = 4
)

// Offsets of the fields after the EUI64 in the initialization vector and the seed vector.
const (
	markerOffset    = 8
	flagsOffset     = 9
	counterOffset   = 10
	trailerOffset   = 14
	nonceOffset     = 8
	signatureOffset = 12
)

// Sentinel errors; callers match them with errors.Is.
var (
	ErrKeySize       = errors.New("key must be 16 bytes")
	ErrNonceSize     = errors.New("nonce must be 4 bytes")
	ErrSignatureSize = errors.New("signature must be 4 bytes")
)

// Block is the AES128 block cipher of a 16-byte key.
func Block(key []byte) (cipher.Block, error) {
	if len(key) != KeySize {
		return nil, ErrKeySize
	}
	return aes.NewCipher(key)
}

// InitializationVector lays out the vector of every mioty CMAC and counter
// mode step: EUI64, marker, flags, a 32-bit counter and a 16-bit trailer,
// big-endian (radio specification Figure 3-15, AL 1.1.0 Figures 1, 6 and 9).
func InitializationVector(epEUI uint64, marker, flags byte, counter uint32, trailer uint16) []byte {
	iv := make([]byte, aes.BlockSize)
	binary.BigEndian.PutUint64(iv, epEUI)
	iv[markerOffset] = marker
	iv[flagsOffset] = flags
	binary.BigEndian.PutUint32(iv[counterOffset:], counter)
	binary.BigEndian.PutUint16(iv[trailerOffset:], trailer)
	return iv
}

// TruncatedCMAC is the AES128-CMAC (RFC 4493) of the concatenated parts, cut
// to its 32 most significant bits.
func TruncatedCMAC(key []byte, parts ...[]byte) ([]byte, error) {
	block, err := Block(key)
	if err != nil {
		return nil, err
	}
	mac, err := cmac.NewWithTagSize(block, SignatureSize)
	if err != nil {
		return nil, err
	}
	for _, part := range parts {
		if _, err := mac.Write(part); err != nil {
			return nil, err
		}
	}
	return mac.Sum(nil), nil
}

// SessionKey encrypts the seed vector EUI64 | nonce | signature as one AES128
// ECB block (radio specification Figure 3-16, AL 1.1.0 Figures 3 and 4).
func SessionKey(key []byte, epEUI uint64, nonce, signature []byte) ([]byte, error) {
	if len(nonce) != NonceSize {
		return nil, ErrNonceSize
	}
	if len(signature) != SignatureSize {
		return nil, ErrSignatureSize
	}
	block, err := Block(key)
	if err != nil {
		return nil, err
	}
	seed := make([]byte, aes.BlockSize)
	binary.BigEndian.PutUint64(seed, epEUI)
	copy(seed[nonceOffset:], nonce)
	copy(seed[signatureOffset:], signature)
	sessionKey := make([]byte, KeySize)
	block.Encrypt(sessionKey, seed)
	return sessionKey, nil
}
