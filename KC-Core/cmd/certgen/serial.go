package main

import (
	"crypto/rand"
	"fmt"
	"math/big"
)

// serialBytes sizes a certificate serial at 128 random bits.
const serialBytes = 16

// serialTopBit is set on the serial's first byte to keep its full width.
const serialTopBit = 0x80

// maxSerialOctets is the RFC 5280 section 4.1.2.2 limit on a serial's length.
const maxSerialOctets = 20

// newSerial draws a positive 128-bit certificate serial from crypto/rand.
func newSerial() (*big.Int, error) {
	buf := make([]byte, serialBytes)
	if _, err := rand.Read(buf); err != nil {
		return nil, fmt.Errorf("%s: %w", errMsgFailedToGenerateSerialNumber, err)
	}
	buf[0] |= serialTopBit
	return new(big.Int).SetBytes(buf), nil
}
