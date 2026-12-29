package applayer

import (
	"encoding/binary"
	"errors"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/blueprint"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/miotycrypto"
)

// MaxDownlinkPayload is the largest user data of one downlink, protection fields included (radio protocol §3.6.6.3).
const MaxDownlinkPayload = 200

// ErrPayloadTooLong is returned for data that does not fit one downlink once protected; callers match it with errors.Is.
var ErrPayloadTooLong = errors.New("protected data exceeds the downlink size")

// SealInput is what protects the application data of one command.
type SealInput struct {
	SessionKey []byte
	EpEUI      uint64
	// Counter is the packet counter the telegram is bound to: the network packet
	// counter of the uplink that opened the window, or the application packet
	// counter of the application key, by the mode's counter.
	Counter uint32
	Data    []byte
}

// Sealer turns application data into the payload of one cryptography mode (AL 1.1.0 §3.6).
type Sealer interface {
	Seal(in SealInput) ([]byte, error)
}

// sealers is the registration of every mode that protects a shared network,
// built from the one description of the modes.
var sealers = registerSealers()

func registerSealers() map[blueprint.CryptoMode]Sealer {
	registered := make(map[blueprint.CryptoMode]Sealer)
	for _, mode := range blueprint.CryptoModes() {
		switch {
		case !mode.ProtectsSharedNetwork():
		case mode.Counter == blueprint.CounterApplication:
			registered[mode.Mode] = countedSealer{mode: mode}
		default:
			registered[mode.Mode] = signedSealer{mode: mode}
		}
	}
	return registered
}

// SealerFor returns the sealer of a mode; false for a mode that cannot protect a shared network.
func SealerFor(mode blueprint.CryptoMode) (Sealer, bool) {
	sealer, found := sealers[mode]
	return sealer, found
}

// PlainLimit is the largest application data a mode can protect inside one downlink.
func PlainLimit(mode blueprint.ModeDescription) int { return MaxDownlinkPayload - mode.Overhead() }

// signedSealer builds the payload of the authenticity modes: ciphertext and signature (Figure 12).
type signedSealer struct{ mode blueprint.ModeDescription }

func (s signedSealer) Seal(in SealInput) ([]byte, error) {
	if len(in.Data) > PlainLimit(s.mode) {
		return nil, ErrPayloadTooLong
	}
	ciphertext, err := CryptDownlink(in.SessionKey, in.EpEUI, in.Counter, in.Data)
	if err != nil {
		return nil, err
	}
	signature, err := DownlinkSignature(in.SessionKey, in.EpEUI, in.Counter, ciphertext)
	if err != nil {
		return nil, err
	}
	return append(ciphertext, signature...), nil
}

// countedSealer builds the payload of the agnosticity modes: the transmitted
// counter, ciphertext and signature (Figure 13); the signature covers the counter field too.
type countedSealer struct{ mode blueprint.ModeDescription }

func (s countedSealer) Seal(in SealInput) ([]byte, error) {
	if len(in.Data) > PlainLimit(s.mode) {
		return nil, ErrPayloadTooLong
	}
	ciphertext, err := CryptDownlink(in.SessionKey, in.EpEUI, in.Counter, in.Data)
	if err != nil {
		return nil, err
	}
	field := transmittedField(in.Counter)
	signature, err := DownlinkSignature(in.SessionKey, in.EpEUI, in.Counter, field, ciphertext)
	if err != nil {
		return nil, err
	}
	payload := make([]byte, 0, CounterSize+len(ciphertext)+miotycrypto.SignatureSize)
	payload = append(payload, field...)
	payload = append(payload, ciphertext...)
	return append(payload, signature...), nil
}

// transmittedField is the 24 least significant bits of the counter, big-endian (AL 1.1.0 §3.5).
func transmittedField(counter uint32) []byte {
	return binary.BigEndian.AppendUint32(nil, counter)[1:]
}
