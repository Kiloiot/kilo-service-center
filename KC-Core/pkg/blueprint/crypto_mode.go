package blueprint

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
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

// CounterSource is the packet counter a mode protects its data with.
type CounterSource int

// Counters of the cryptography modes (AL 1.1.0 §3.3, §3.5).
const (
	CounterNone CounterSource = iota
	CounterNetwork
	CounterApplication
)

// Fields a mode adds to the application data (AL 1.1.0 Figures 12 and 13).
const (
	signatureBytes          = 4
	applicationCounterBytes = 3
)

// ModeDescription is what every part of the service center knows about a
// cryptography mode: the report, the check on save, readings and commands.
type ModeDescription struct {
	Mode          CryptoMode
	Encrypted     bool
	Authenticated bool
	// ForwardSecret keys roll with every over-the-air attachment, so the mode needs one (AL 1.1.0 §3.2).
	ForwardSecret bool
	Counter       CounterSource
}

// cryptoModes is the only registration of a cryptography mode.
var cryptoModes = map[CryptoMode]ModeDescription{
	CryptoModeNone:               {Mode: CryptoModeNone, Counter: CounterNone},
	CryptoModeConfidentiality:    {Mode: CryptoModeConfidentiality, Encrypted: true, Counter: CounterNetwork},
	CryptoModeAuthenticity:       {Mode: CryptoModeAuthenticity, Encrypted: true, Authenticated: true, Counter: CounterNetwork},
	CryptoModeConfidentialityPFS: {Mode: CryptoModeConfidentialityPFS, Encrypted: true, ForwardSecret: true, Counter: CounterNetwork},
	CryptoModeAuthenticityPFS: {
		Mode: CryptoModeAuthenticityPFS, Encrypted: true, Authenticated: true, ForwardSecret: true, Counter: CounterNetwork,
	},
	CryptoModeAgnosticity: {Mode: CryptoModeAgnosticity, Encrypted: true, Authenticated: true, Counter: CounterApplication},
	CryptoModeAgnosticityPFS: {
		Mode: CryptoModeAgnosticityPFS, Encrypted: true, Authenticated: true, ForwardSecret: true, Counter: CounterApplication,
	},
}

// CryptoModes describes every cryptography mode in the order of AL 1.1.0 Table 19.
func CryptoModes() []ModeDescription {
	modes := slices.Collect(maps.Values(cryptoModes))
	slices.SortFunc(modes, func(a, b ModeDescription) int { return cmp.Compare(a.Mode, b.Mode) })
	return modes
}

// Describe returns the description of a mode PayloadFormat.CryptoMode resolved.
func (m CryptoMode) Describe() ModeDescription { return cryptoModes[m] }

// ProtectsSharedNetwork reports whether the mode hides the data from every
// base station and proves who sent it, which a network of foreign stations requires.
func (d ModeDescription) ProtectsSharedNetwork() bool { return d.Encrypted && d.Authenticated }

// Overhead is how many bytes the mode adds to the application data.
func (d ModeDescription) Overhead() int {
	overhead := 0
	if d.Authenticated {
		overhead += signatureBytes
	}
	if d.Counter == CounterApplication {
		overhead += applicationCounterBytes
	}
	return overhead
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
