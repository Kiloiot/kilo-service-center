package bssci

import (
	"bytes"
	"errors"
	"runtime"
	"testing"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/nettransport"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/nettransport/nettransporttest"
)

// maxDecodeAllocBytes is far above any real frame's decode cost and far below
// what a forged element count makes the decoder reserve.
const maxDecodeAllocBytes = 4 << 20

func TestDecodeMessageRefusesForgedSizesWithoutAllocating(t *testing.T) {
	cases := map[string][]byte{
		"array32 count in a map value": {0x81, 0xa1, 'a', 0xdd, 0xff, 0xff, 0xff, 0xff},
		"nested array32 headers":       append([]byte{0x81, 0xa1, 'a'}, bytes.Repeat([]byte{0xdd, 0xff, 0xff, 0xff, 0xff}, 64)...),
		"deep nesting":                 append(append([]byte{0x81, 0xa1, 'a'}, bytes.Repeat([]byte{0x91}, 1<<16)...), 0xc0),
	}
	for name, frame := range cases {
		t.Run(name, func(t *testing.T) {
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			_, err := decodeMessage(frame, EncodingMessagePack)
			runtime.ReadMemStats(&after)
			if err == nil {
				t.Fatal("forged frame decoded without error")
			}
			if grew := after.TotalAlloc - before.TotalAlloc; grew > maxDecodeAllocBytes {
				t.Fatalf("decoding allocated %d bytes, limit %d", grew, maxDecodeAllocBytes)
			}
		})
	}
}

func TestDecodeMessageRefusesAmplifyingStructuresWithoutAllocating(t *testing.T) {
	encodings := map[string]map[string][]byte{
		EncodingMessagePack: nettransporttest.AmplifyingMessagePackFrames(),
		EncodingJSON:        nettransporttest.AmplifyingJSONFrames(),
	}
	for encoding, frames := range encodings {
		for name, frame := range frames {
			t.Run(encoding+"/"+name, func(t *testing.T) {
				var before, after runtime.MemStats
				runtime.GC()
				runtime.ReadMemStats(&before)
				_, err := decodeMessage(frame, encoding)
				runtime.ReadMemStats(&after)
				if !errors.Is(err, nettransport.ErrPayloadStructureTooLarge) {
					t.Fatalf("amplifying frame not refused by the structure limit: %v", err)
				}
				if grew := after.TotalAlloc - before.TotalAlloc; grew > maxDecodeAllocBytes {
					t.Fatalf("decoding allocated %d bytes, limit %d", grew, maxDecodeAllocBytes)
				}
			})
		}
	}
}
