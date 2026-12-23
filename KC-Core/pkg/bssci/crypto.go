package bssci

import (
	"crypto/subtle"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/miotycrypto"
)

// AttachSignature is the attach signature per MIOTY radio spec §3.7.1.3: the
// CMAC over the Fig. 3-15 initialization vector under the 16-byte pre-shared
// network key, truncated to 4 bytes.
func AttachSignature(epEUI uint64, attachCnt uint32, key []byte) ([]byte, error) {
	return miotycrypto.TruncatedCMAC(key,
		miotycrypto.InitializationVector(epEUI, attachIVMarker, attachIVFlags, attachCnt, attachIVTrailer))
}

// ValidateAttachSignature validates the attach signature an endpoint sent with its attach counter.
func ValidateAttachSignature(epEUI uint64, attachCnt uint32, signature []byte, key []byte) error {
	if len(signature) != miotycrypto.SignatureSize {
		return errSignatureMustBeExactly4Bytes
	}
	expected, err := AttachSignature(epEUI, attachCnt, key)
	if err != nil {
		return err
	}
	if subtle.ConstantTimeCompare(expected, signature) != 1 {
		return errCryptoSignatureMismatch
	}
	return nil
}

// DeriveSessionKey derives the session-specific network key per MIOTY radio spec §3.7.1.3:
// one AES-128 ECB block over the Fig. 3-16 seed under the 16-byte pre-shared network key.
func DeriveSessionKey(epEUI uint64, nonce []byte, signature []byte, key []byte) ([]byte, error) {
	return miotycrypto.SessionKey(key, epEUI, nonce, signature)
}
