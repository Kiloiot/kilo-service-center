package blueprint

import (
	"fmt"
	"strconv"
	"strings"
)

// CryptoMode is an application layer cryptography mode (AL 1.1.0 Table 19).
type CryptoMode uint8

// Application layer cryptography modes (AL 1.1.0 Table 19).
const (
	CryptoModeNone               CryptoMode = 0x00
	CryptoModeConfidentiality    CryptoMode = 0x01
	CryptoModeAuthenticity       CryptoMode = 0x11
	CryptoModeConfidentialityPFS CryptoMode = 0x21
	CryptoModeAuthenticityPFS    CryptoMode = 0x31
	CryptoModeAgnosticity        CryptoMode = 0x41
	CryptoModeAgnosticityPFS     CryptoMode = 0x51
)

const (
	cryptoModeBits      = 8
	hexPrefix           = "0x"
	decimalBase         = 10
	hexBase             = 16
	detailFmtCryptoMode = "crypto %q"
)

var cryptoModes = map[CryptoMode]struct{}{
	CryptoModeNone: {}, CryptoModeConfidentiality: {}, CryptoModeAuthenticity: {}, CryptoModeConfidentialityPFS: {},
	CryptoModeAuthenticityPFS: {}, CryptoModeAgnosticity: {}, CryptoModeAgnosticityPFS: {},
}

// Protected reports whether the payload needs an application key before it can be read.
func (m CryptoMode) Protected() bool {
	return m != CryptoModeNone
}

// CryptoMode resolves the declared mode; a format without one, or with a null or empty one, is unprotected.
// Text in decimal or hexadecimal notation is accepted beside the integer of the specification.
func (f *PayloadFormat) CryptoMode() (CryptoMode, error) {
	if f.Crypto == "" || f.Crypto == jsonNull || f.Crypto == jsonEmptyText {
		return CryptoModeNone, nil
	}
	digits, base := f.Crypto, decimalBase
	if hex, found := strings.CutPrefix(strings.ToLower(f.Crypto), hexPrefix); found {
		digits, base = hex, hexBase
	}
	value, err := strconv.ParseUint(digits, base, cryptoModeBits)
	if err == nil {
		mode := CryptoMode(value)
		if _, known := cryptoModes[mode]; known {
			return mode, nil
		}
	}
	return CryptoModeNone, &ValidationError{Token: ErrInvalidCryptoMode, Detail: fmt.Sprintf(detailFmtCryptoMode, f.Crypto)}
}
