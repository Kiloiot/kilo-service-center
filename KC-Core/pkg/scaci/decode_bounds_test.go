package scaci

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

func TestDecodePayloadRefusesForgedSizesWithoutAllocating(t *testing.T) {
	cases := map[string][]byte{
		"array32 count in a map value": {0x81, 0xa1, 'a', 0xdd, 0xff, 0xff, 0xff, 0xff},
		"nested array32 headers":       append([]byte{0x81, 0xa1, 'a'}, bytes.Repeat([]byte{0xdd, 0xff, 0xff, 0xff, 0xff}, 64)...),
		"deep nesting":                 append(append([]byte{0x81, 0xa1, 'a'}, bytes.Repeat([]byte{0x91}, 1<<16)...), 0xc0),
	}
	for name, frame := range cases {
		t.Run(name, func(t *testing.T) {
			var msg map[string]interface{}
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			err := decodePayload(frame, &msg)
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

func TestDecodePayloadRefusesAmplifyingStructuresWithoutAllocating(t *testing.T) {
	frames := nettransporttest.AmplifyingMessagePackFrames()
	for name, frame := range nettransporttest.AmplifyingJSONFrames() {
		frames["json "+name] = frame
	}
	for name, frame := range frames {
		t.Run(name, func(t *testing.T) {
			var msg map[string]interface{}
			var before, after runtime.MemStats
			runtime.GC()
			runtime.ReadMemStats(&before)
			err := decodePayload(frame, &msg)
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
