// Package testdevice is an end point written only from the formulas of the
// MIOTY Application Layer Specification 1.1.0, section 3, for tests. It shares
// no code with the application layer package it checks: a downlink that this
// device opens and verifies byte for byte is proven by the specification, not
// by the code that built it.
package testdevice

import (
	"crypto/aes"
	"crypto/cipher"
	"encoding/binary"
	"errors"
)

// Cryptography modes (AL 1.1.0 Table 19).
const (
	ModeNone               = 0x00
	ModeConfidentiality    = 0x01
	ModeAuthenticity       = 0x11
	ModeConfidentialityPFS = 0x21
	ModeAuthenticityPFS    = 0x31
	ModeAgnosticity        = 0x41
	ModeAgnosticityPFS     = 0x51
)

// Errors a device answers a payload with.
var (
	ErrSignature = errors.New("signature does not verify")
	ErrReplay    = errors.New("application packet counter did not advance")
	ErrShort     = errors.New("payload is shorter than its fields")
	ErrMode      = errors.New("unknown cryptography mode")
)

// Fields of the vectors (AL 1.1.0 Figures 1, 6 and 9) and of the protected payloads (AL 1.1.0 Figures 10 to 13).
const (
	flagsUplink   = 0x10
	flagsDownlink = 0x11
	// flagsAttach and markerAttach fill the vector of the attachment nonce (AL 1.1.0 Figure 1).
	flagsAttach  = 0x10
	markerAttach = 0xFF
	// markerData fills the vectors of encryption and signature (AL 1.1.0 Figures 6 and 9).
	markerData = 0x00
	// lastBlock is the block number of the signature vector and of the attachment nonce.
	lastBlock = 0xFFFF
	blockSize = 16
	// signatureSize is the CMAC cut to its most significant bytes (AL 1.1.0 §3.4).
	signatureSize = 4
	// counterFieldSize is the transmitted part of the application packet counter (AL 1.1.0 §3.5).
	counterFieldSize = 3
	epoch            = 1 << 24
	// cmacPadding starts the padding of an incomplete last block (RFC 4493 §2.4).
	cmacPadding = 0x80
	// cmacReduction folds in the field polynomial when a bit fell out (RFC 4493 §2.3).
	cmacReduction = 0x87
)

// Device holds the keys of one end point and the highest application packet
// counter it accepted.
type Device struct {
	eui       uint64
	appKey    [blockSize]byte
	chainKey  [blockSize]byte
	session   [blockSize]byte
	lastCount *uint32
}

// New creates an end point with its preshared application key; before any
// attachment its session key is the application key (AL 1.1.0 §3.1.1).
func New(eui uint64, appKey []byte) *Device {
	d := &Device{eui: eui}
	copy(d.appKey[:], appKey)
	d.chainKey, d.session = d.appKey, d.appKey
	return d
}

// SessionKey is the application session key in force.
func (d *Device) SessionKey() []byte { return append([]byte(nil), d.session[:]...) }

// AttachmentNonce is the CMAC of Figure 1 under the key the session key derives from, cut to its most significant bytes (AL 1.1.0 §3.1.2).
func (d *Device) AttachmentNonce(attachCnt uint32) []byte {
	return cmac(d.chainKey[:], vector(d.eui, markerAttach, flagsAttach, attachCnt, lastBlock))[:signatureSize]
}

// Attach starts a session: the seed vector of Figure 3 is encrypted under the
// application key, or under the previous session key for forward secrecy (AL 1.1.0 §3.2).
func (d *Device) Attach(attachCnt uint32, networkSignature []byte, forwardSecret bool) {
	if forwardSecret {
		d.chainKey = d.session
	}
	seed := make([]byte, 0, blockSize)
	seed = binary.BigEndian.AppendUint64(seed, d.eui)
	seed = append(seed, d.AttachmentNonce(attachCnt)...)
	seed = append(seed, networkSignature...)
	newBlock(d.chainKey[:]).Encrypt(d.session[:], seed)
	d.lastCount = nil
}

// HasAccepted tells the end point the highest application packet counter it has already accepted.
func (d *Device) HasAccepted(counter uint32) { d.lastCount = &counter }

// SealUplink protects data as the end point sends it (Figures 10 to 13), with the uplink flags.
func (d *Device) SealUplink(mode byte, packetCnt uint32, data []byte) ([]byte, error) {
	cipherText := d.crypt(flagsUplink, packetCnt, data)
	switch mode {
	case ModeNone:
		return data, nil
	case ModeConfidentiality, ModeConfidentialityPFS:
		return cipherText, nil
	case ModeAuthenticity, ModeAuthenticityPFS:
		return append(cipherText, d.signature(flagsUplink, packetCnt, cipherText)...), nil
	case ModeAgnosticity, ModeAgnosticityPFS:
		field := binary.BigEndian.AppendUint32(nil, packetCnt)[1:]
		signed := append(append([]byte(nil), field...), cipherText...)
		return append(signed, d.signature(flagsUplink, packetCnt, signed)...), nil
	}
	return nil, ErrMode
}

// OpenDownlink verifies and decrypts a downlink payload. networkCnt is the
// packet counter of the uplink that opened the window; the agnosticity modes
// recover their own counter from the payload and accept only a higher one.
func (d *Device) OpenDownlink(mode byte, networkCnt uint32, payload []byte) ([]byte, error) {
	switch mode {
	case ModeNone:
		return payload, nil
	case ModeConfidentiality, ModeConfidentialityPFS:
		return d.crypt(flagsDownlink, networkCnt, payload), nil
	case ModeAuthenticity, ModeAuthenticityPFS:
		return d.openAuthenticated(networkCnt, payload)
	case ModeAgnosticity, ModeAgnosticityPFS:
		return d.openCounted(payload)
	}
	return nil, ErrMode
}

func (d *Device) openAuthenticated(networkCnt uint32, payload []byte) ([]byte, error) {
	if len(payload) < signatureSize {
		return nil, ErrShort
	}
	cipherText, signature := payload[:len(payload)-signatureSize], payload[len(payload)-signatureSize:]
	if !equal(d.signature(flagsDownlink, networkCnt, cipherText), signature) {
		return nil, ErrSignature
	}
	return d.crypt(flagsDownlink, networkCnt, cipherText), nil
}

func (d *Device) openCounted(payload []byte) ([]byte, error) {
	if len(payload) < counterFieldSize+signatureSize {
		return nil, ErrShort
	}
	field := uint32(payload[0])<<16 | uint32(payload[1])<<8 | uint32(payload[2])
	counter := field
	if d.lastCount != nil {
		counter = *d.lastCount&^(epoch-1) | field
		if counter <= *d.lastCount {
			counter += epoch
		}
	}
	signed, signature := payload[:len(payload)-signatureSize], payload[len(payload)-signatureSize:]
	if !equal(d.signature(flagsDownlink, counter, signed), signature) {
		return nil, ErrSignature
	}
	if d.lastCount != nil && counter <= *d.lastCount {
		return nil, ErrReplay
	}
	d.lastCount = &counter
	return d.crypt(flagsDownlink, counter, payload[counterFieldSize:len(payload)-signatureSize]), nil
}

// crypt is counter mode: each block of data is combined with the encrypted
// vector of Figure 6 carrying the block number (AL 1.1.0 §3.3).
func (d *Device) crypt(flags byte, packetCnt uint32, data []byte) []byte {
	block := newBlock(d.session[:])
	out := make([]byte, len(data))
	for index := 0; index*blockSize < len(data); index++ {
		seed := make([]byte, blockSize)
		block.Encrypt(seed, vector(d.eui, markerData, flags, packetCnt, uint16(index)))
		for i := index * blockSize; i < len(data) && i < (index+1)*blockSize; i++ {
			out[i] = data[i] ^ seed[i-index*blockSize]
		}
	}
	return out
}

// signature is the CMAC over the vector of Figure 9 followed by the signed
// fields, cut to its most significant bytes (AL 1.1.0 §3.4).
func (d *Device) signature(flags byte, packetCnt uint32, signed []byte) []byte {
	message := append(vector(d.eui, markerData, flags, packetCnt, lastBlock), signed...)
	return cmac(d.session[:], message)[:signatureSize]
}

// vector lays out the 16 bytes of Figures 1, 6 and 9.
func vector(eui uint64, marker, flags byte, counter uint32, tail uint16) []byte {
	v := binary.BigEndian.AppendUint64(nil, eui)
	v = append(v, marker, flags)
	v = binary.BigEndian.AppendUint32(v, counter)
	return binary.BigEndian.AppendUint16(v, tail)
}

// newBlock builds the AES block of a key; every key of the device is 16 bytes, so a failure is a defect of the test.
func newBlock(key []byte) cipher.Block {
	block, err := aes.NewCipher(key)
	if err != nil {
		panic(err)
	}
	return block
}

func equal(a, b []byte) bool {
	if len(a) != len(b) {
		return false
	}
	var diff byte
	for i := range a {
		diff |= a[i] ^ b[i]
	}
	return diff == 0
}

// cmac is AES-128-CMAC (NIST SP 800-38B, RFC 4493), written out step by step.
func cmac(key, message []byte) []byte {
	block := newBlock(key)
	zero := make([]byte, blockSize)
	k1 := make([]byte, blockSize)
	block.Encrypt(k1, zero)
	k1 = double(k1)
	k2 := double(k1)

	blocks := (len(message) + blockSize - 1) / blockSize
	complete := blocks > 0 && len(message)%blockSize == 0
	if blocks == 0 {
		blocks = 1
	}
	last := make([]byte, blockSize)
	if complete {
		copy(last, message[(blocks-1)*blockSize:])
		xor(last, k1)
	} else {
		rest := message[(blocks-1)*blockSize:]
		copy(last, rest)
		last[len(rest)] = cmacPadding
		xor(last, k2)
	}
	state := make([]byte, blockSize)
	for i := 0; i < blocks-1; i++ {
		xor(state, message[i*blockSize:(i+1)*blockSize])
		block.Encrypt(state, state)
	}
	xor(state, last)
	block.Encrypt(state, state)
	return state
}

// double multiplies by x in GF(2^128): shift left one bit, and fold in the reduction when a bit fell out.
func double(in []byte) []byte {
	out := make([]byte, len(in))
	carry := byte(0)
	for i := len(in) - 1; i >= 0; i-- {
		out[i] = in[i]<<1 | carry
		carry = in[i] >> 7
	}
	if carry == 1 {
		out[len(out)-1] ^= cmacReduction
	}
	return out
}

func xor(dst, src []byte) {
	for i := range src {
		dst[i] ^= src[i]
	}
}
