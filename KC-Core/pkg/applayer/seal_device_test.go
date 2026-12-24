package applayer

import (
	"bytes"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Kiloiot/kilo-service-center/KC-Core/internal/testsupport/testdevice"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/blueprint"
)

func sealWith(t *testing.T, mode blueprint.CryptoMode, key []byte, counter uint32, data []byte) []byte {
	t.Helper()
	sealer, ok := SealerFor(mode)
	require.True(t, ok)
	sealed, err := sealer.Seal(SealInput{SessionKey: key, EpEUI: annexEUI, Counter: counter, Data: data})
	require.NoError(t, err)
	return sealed
}

func plainOf(size int) []byte {
	data := make([]byte, size)
	for i := range data {
		data[i] = byte(i*7 + 3)
	}
	return data
}

// The bytes the sealers make are opened and verified by an end point written only from the specification.
func TestSealedBytesAreOpenedByTheIndependentDevice(t *testing.T) {
	key := unhex(t, annexSessionKey)
	type kind struct {
		modes []blueprint.CryptoMode
		sizes []int
	}
	signed := kind{[]blueprint.CryptoMode{blueprint.CryptoModeAuthenticity, blueprint.CryptoModeAuthenticityPFS}, []int{0, 1, 195, 196}}
	counted := kind{[]blueprint.CryptoMode{blueprint.CryptoModeAgnosticity, blueprint.CryptoModeAgnosticityPFS}, []int{0, 1, 192, 193}}
	counters := []uint32{0, 0x00FFFFFF, 0x01000000, 0xFFFFFFFF}

	for _, k := range []kind{signed, counted} {
		for _, mode := range k.modes {
			for _, size := range k.sizes {
				for _, counter := range counters {
					name := fmt.Sprintf("mode %#x size %d counter %#x", uint8(mode), size, counter)
					device := testdevice.New(annexEUI, key)
					if k.modes[0] == blueprint.CryptoModeAgnosticity && counter > 0 {
						device.HasAccepted(counter - 1)
					}
					data := plainOf(size)
					sealed := sealWith(t, mode, key, counter, data)
					assert.LessOrEqual(t, len(sealed), MaxDownlinkPayload, name)
					opened, err := device.OpenDownlink(byte(mode), counter, sealed)
					require.NoError(t, err, name)
					assert.True(t, bytes.Equal(data, opened), name)
				}
			}
		}
	}
}

func TestIndependentDeviceRefusesTamperedWrongCounterAndReplayedBytes(t *testing.T) {
	key := unhex(t, annexSessionKey)
	data := plainOf(10)
	for _, mode := range []blueprint.CryptoMode{blueprint.CryptoModeAuthenticity, blueprint.CryptoModeAuthenticityPFS} {
		sealed := sealWith(t, mode, key, 9, data)
		_, err := testdevice.New(annexEUI, key).OpenDownlink(byte(mode), 10, sealed)
		assert.ErrorIs(t, err, testdevice.ErrSignature, "bound to the counter of its window")
		for i := range sealed {
			tampered := append([]byte(nil), sealed...)
			tampered[i] ^= 0x01
			_, err := testdevice.New(annexEUI, key).OpenDownlink(byte(mode), 9, tampered)
			assert.ErrorIs(t, err, testdevice.ErrSignature, "byte %d", i)
		}
	}
	for _, mode := range []blueprint.CryptoMode{blueprint.CryptoModeAgnosticity, blueprint.CryptoModeAgnosticityPFS} {
		sealed := sealWith(t, mode, key, 9, data)
		device := testdevice.New(annexEUI, key)
		_, err := device.OpenDownlink(byte(mode), 0, sealed)
		require.NoError(t, err)
		_, err = device.OpenDownlink(byte(mode), 0, sealed)
		assert.Error(t, err, "the same bytes again are refused")
		for i := range sealed {
			tampered := append([]byte(nil), sealed...)
			tampered[i] ^= 0x01
			_, err := testdevice.New(annexEUI, key).OpenDownlink(byte(mode), 0, tampered)
			assert.Error(t, err, "byte %d", i)
		}
		_, err = testdevice.New(annexEUI, unhex(t, annexAppKeyOther)).OpenDownlink(byte(mode), 0, sealed)
		assert.ErrorIs(t, err, testdevice.ErrSignature, "another key")
	}
}
