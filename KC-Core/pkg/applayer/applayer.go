// Package applayer implements the application layer cryptography of the
// MIOTY Application Layer Specification 1.1.0, section 3: application session
// keys, counter mode encryption, CMAC application signatures, the application
// packet counter and the payload layouts of the cryptography modes.
package applayer

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/binary"
	"errors"
	"math"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/miotycrypto"
)

// CounterSize is the transmitted part of the application packet counter (AL 1.1.0 §3.5).
const CounterSize = 3

// MaxSessionKeySteps bounds the attach counters one forward secret derivation walks; AL 1.1.0 §3.2 leaves the limit open.
const MaxSessionKeySteps = 1 << 16

// Initialization vector fields of the attachment nonce (Figure 1), counter mode (Figure 6) and CMAC (Figure 9).
const (
	nonceIVMarker  = 0xFF
	nonceIVFlags   = 0x10
	nonceIVTrailer = 0xFFFF

	cipherIVMarker = 0x00
	uplinkFlags    = 0x10
	downlinkFlags  = 0x11
	// signatureBlockCounter never numbers a data block, so the CMAC vector differs from every keystream vector (AL 1.1.0 §3.4).
	signatureBlockCounter = 0xFFFF
)

// Application packet counter recovery (AL 1.1.0 §3.5).
const (
	counterEpoch = 1 << 24
	counterMask  = counterEpoch - 1
)

// keyCheckLabel separates key check values from every other use of a key.
const keyCheckLabel = "kilocenter application layer key check"

// counterKeyLabel separates counter fingerprints from every other use of a key.
const counterKeyLabel = "kilocenter application layer counter key"

// Sentinel errors of the application layer cryptography; callers match them with errors.Is.
var (
	ErrDataTooLong        = errors.New("application data exceeds the block counter range")
	ErrNonceMismatch      = errors.New("attachment nonce was not signed with this key")
	ErrSignatureMismatch  = errors.New("application signature does not verify")
	ErrAttachCounterOrder = errors.New("attach counter is not ahead of the session key")
	ErrTooManySteps       = errors.New("attach counter is too far ahead of the session key")
	ErrPayloadTooShort    = errors.New("payload is shorter than its cryptography fields")
)

// AttachSignatures returns the network attach signature of an attach counter (radio specification §3.7.1.3).
type AttachSignatures func(attachCnt uint32) ([]byte, error)

// AttachmentNonce signs an over-the-air attachment in the application domain (AL 1.1.0 §3.1.2, Figures 1 and 2).
func AttachmentNonce(key []byte, epEUI uint64, attachCnt uint32) ([]byte, error) {
	return miotycrypto.TruncatedCMAC(key,
		miotycrypto.InitializationVector(epEUI, nonceIVMarker, nonceIVFlags, attachCnt, nonceIVTrailer))
}

// OverTheAirSessionKey derives the application session key of an over-the-air
// attachment after verifying its attachment nonce against key (AL 1.1.0 §3.1.2).
func OverTheAirSessionKey(key []byte, epEUI uint64, attachCnt uint32, nonce, attachSignature []byte) ([]byte, error) {
	if len(nonce) != miotycrypto.NonceSize {
		return nil, miotycrypto.ErrNonceSize
	}
	expected, err := AttachmentNonce(key, epEUI, attachCnt)
	if err != nil {
		return nil, err
	}
	if subtle.ConstantTimeCompare(expected, nonce) != 1 {
		return nil, ErrNonceMismatch
	}
	return miotycrypto.SessionKey(key, epEUI, nonce, attachSignature)
}

// ForwardSessionKey derives the forward secret session key of attach counter
// to from the session key of attach counter from, one attach counter at a time
// (AL 1.1.0 §3.2). signatures signs the attachments in between; the last one
// carries nonce and attachSignature, and its nonce is verified.
func ForwardSessionKey(
	sessionKey []byte, epEUI uint64, from, to uint32, nonce, attachSignature []byte, signatures AttachSignatures,
) ([]byte, error) {
	if to <= from {
		return nil, ErrAttachCounterOrder
	}
	if to-from > MaxSessionKeySteps {
		return nil, ErrTooManySteps
	}
	key := sessionKey
	for attachCnt := from + 1; attachCnt < to; attachCnt++ {
		stepNonce, err := AttachmentNonce(key, epEUI, attachCnt)
		if err != nil {
			return nil, err
		}
		stepSignature, err := signatures(attachCnt)
		if err != nil {
			return nil, err
		}
		if key, err = miotycrypto.SessionKey(key, epEUI, stepNonce, stepSignature); err != nil {
			return nil, err
		}
	}
	return OverTheAirSessionKey(key, epEUI, to, nonce, attachSignature)
}

// CryptUplink encrypts or decrypts uplink application data in counter mode (AL 1.1.0 §3.3, Figures 5 and 6).
func CryptUplink(sessionKey []byte, epEUI uint64, packetCnt uint32, data []byte) ([]byte, error) {
	return crypt(uplinkFlags, sessionKey, epEUI, packetCnt, data)
}

// CryptDownlink encrypts or decrypts downlink application data; the flags field tells it from an uplink (AL 1.1.0 §3.3).
func CryptDownlink(sessionKey []byte, epEUI uint64, packetCnt uint32, data []byte) ([]byte, error) {
	return crypt(downlinkFlags, sessionKey, epEUI, packetCnt, data)
}

func crypt(flags byte, sessionKey []byte, epEUI uint64, packetCnt uint32, data []byte) ([]byte, error) {
	if len(data) > signatureBlockCounter*aes.BlockSize {
		return nil, ErrDataTooLong
	}
	block, err := miotycrypto.Block(sessionKey)
	if err != nil {
		return nil, err
	}
	out := make([]byte, len(data))
	iv := miotycrypto.InitializationVector(epEUI, cipherIVMarker, flags, packetCnt, 0)
	cipher.NewCTR(block, iv).XORKeyStream(out, data)
	return out, nil
}

// DownlinkSignature is the application signature over the authenticated fields of a downlink (AL 1.1.0 §3.4).
func DownlinkSignature(sessionKey []byte, epEUI uint64, packetCnt uint32, authenticated ...[]byte) ([]byte, error) {
	return signature(downlinkFlags, sessionKey, epEUI, packetCnt, authenticated...)
}

func signature(flags byte, sessionKey []byte, epEUI uint64, packetCnt uint32, authenticated ...[]byte) ([]byte, error) {
	iv := miotycrypto.InitializationVector(epEUI, cipherIVMarker, flags, packetCnt, signatureBlockCounter)
	return miotycrypto.TruncatedCMAC(sessionKey, append([][]byte{iv}, authenticated...)...)
}

// VerifyUplink checks the application signature of an uplink (AL 1.1.0 §3.4).
func VerifyUplink(sessionKey []byte, epEUI uint64, packetCnt uint32, given []byte, authenticated ...[]byte) error {
	if len(given) != miotycrypto.SignatureSize {
		return miotycrypto.ErrSignatureSize
	}
	expected, err := signature(uplinkFlags, sessionKey, epEUI, packetCnt, authenticated...)
	if err != nil {
		return err
	}
	if subtle.ConstantTimeCompare(expected, given) != 1 {
		return ErrSignatureMismatch
	}
	return nil
}

// SplitSigned separates the ciphertext and the application signature of an
// authenticity mode payload (AL 1.1.0 §3.6, Figure 12).
func SplitSigned(payload []byte) (ciphertext, signature []byte, err error) {
	if len(payload) < miotycrypto.SignatureSize {
		return nil, nil, ErrPayloadTooShort
	}
	split := len(payload) - miotycrypto.SignatureSize
	return payload[:split], payload[split:], nil
}

// CountedPayload is an agnosticity mode payload (AL 1.1.0 §3.6, Figure 13).
type CountedPayload struct {
	// Counter carries the 24 least significant bits of the application packet counter, big-endian.
	Counter    []byte
	Ciphertext []byte
	Signature  []byte
}

// SplitCounted separates the fields of an agnosticity mode payload.
func SplitCounted(payload []byte) (CountedPayload, error) {
	if len(payload) < CounterSize+miotycrypto.SignatureSize {
		return CountedPayload{}, ErrPayloadTooShort
	}
	ciphertext, signature, err := SplitSigned(payload[CounterSize:])
	if err != nil {
		return CountedPayload{}, err
	}
	return CountedPayload{Counter: payload[:CounterSize], Ciphertext: ciphertext, Signature: signature}, nil
}

// TransmittedCounter is the value of the counter field.
func (p CountedPayload) TransmittedCounter() uint32 {
	return uint32(p.Counter[0])<<16 | uint32(p.Counter[1])<<8 | uint32(p.Counter[2])
}

// FirstCounter is the application packet counter of the first telegram seen
// under an application key: AL 1.1.0 §3.5 recovers the upper 8 bits only from
// previous transmissions, so without one they are taken as zero.
func FirstCounter(transmitted uint32) uint32 {
	return transmitted & counterMask
}

// NextCounter is the smallest application packet counter above last whose 24
// least significant bits are transmitted; false when the counter cannot
// advance without wrapping (AL 1.1.0 §3.5).
func NextCounter(last, transmitted uint32) (uint32, bool) {
	counter := last&^counterMask | transmitted&counterMask
	if counter > last {
		return counter, true
	}
	if last&^counterMask == math.MaxUint32&^counterMask {
		return 0, false
	}
	return counter + counterEpoch, true
}

// PreviousCounter is the largest application packet counter not above last
// whose 24 least significant bits are transmitted; false when there is none.
func PreviousCounter(last, transmitted uint32) (uint32, bool) {
	counter := last&^counterMask | transmitted&counterMask
	if counter <= last {
		return counter, true
	}
	if last < counterEpoch {
		return 0, false
	}
	return counter - counterEpoch, true
}

// KeyCheckValue identifies a key in stored state without revealing it; it is
// not part of the specification.
func KeyCheckValue(key []byte) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(keyCheckLabel))
	return mac.Sum(nil)
}

// CounterFingerprint names the application key of one endpoint in the stored counters from the key's check value,
// which outlives the key itself. It depends only on the key and the EUI, so it survives a change of the master
// key and the removal and re-registration of the endpoint.
func CounterFingerprint(keyCheck []byte, epEUI uint64) []byte {
	mac := hmac.New(sha256.New, keyCheck)
	mac.Write([]byte(counterKeyLabel))
	var eui [8]byte
	binary.BigEndian.PutUint64(eui[:], epEUI)
	mac.Write(eui[:])
	return mac.Sum(nil)
}
