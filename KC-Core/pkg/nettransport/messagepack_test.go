package nettransport

import (
	"bytes"
	"errors"
	"math"
	"testing"

	"github.com/vmihailenco/msgpack/v5"
)

func nestedArrayHeaders(depth int) []byte {
	return bytes.Repeat([]byte{mpArray32, 0xff, 0xff, 0xff, 0xff}, depth)
}

func nestedFixarrays(depth int) []byte {
	buf := bytes.Repeat([]byte{mpFixarrayMin | 1}, depth)
	return append(buf, mpNil)
}

func mustMarshal(t *testing.T, v interface{}) []byte {
	t.Helper()
	b, err := msgpack.Marshal(v)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return b
}

func TestValidateMessagePackAcceptsWellFormedValues(t *testing.T) {
	cases := map[string]interface{}{
		"bssci ulData": map[string]interface{}{
			"command": "ulData", "opId": int64(2120), "epEui": uint64(7), "rxTime": uint64(1785502324000000000),
			"packetCnt": uint32(42), "snr": 0.0, "rssi": 0.0, "eqSnr": float32(1.5),
			"userData":   []byte{1, 2, 3, 4, 5, 6, 7, 8},
			"subpackets": map[string]interface{}{"snr": []float64{1, 2}, "rssi": []int8{-80, -81}, "frequency": []int32{1, 2}},
			"dlOpen":     false, "responseExp": true,
		},
		"uint64 max EUI":             map[string]interface{}{"bsEui": uint64(math.MaxUint64)},
		"negative ints":              []interface{}{int8(-1), int16(-300), int32(-70000), int64(math.MinInt64)},
		"empty containers":           map[string]interface{}{"a": []interface{}{}, "m": map[string]interface{}{}},
		"long string":                map[string]interface{}{"s": string(bytes.Repeat([]byte("x"), 70000))},
		"long binary":                map[string]interface{}{"b": bytes.Repeat([]byte{0xAB}, 70000)},
		"array entries at the limit": map[string]interface{}{"a": make([]int, MaxPayloadElements-1)},
		"nil and bools":              []interface{}{nil, true, false},
	}
	for name, value := range cases {
		t.Run(name, func(t *testing.T) {
			if err := ValidateMessagePack(mustMarshal(t, value)); err != nil {
				t.Fatalf("well-formed value refused: %v", err)
			}
		})
	}
}

func TestValidateMessagePackAcceptsExtensionsAndNestingAtTheLimit(t *testing.T) {
	cases := map[string][]byte{
		"fixext1":        {mpFixext1, 0x01, 0xAA},
		"fixext16":       append([]byte{mpFixext16, 0x01}, make([]byte, 16)...),
		"ext8":           {mpExt8, 0x02, 0x05, 0xAA, 0xBB},
		"depth at limit": nestedFixarrays(MaxPayloadDepth),
	}
	for name, payload := range cases {
		t.Run(name, func(t *testing.T) {
			if err := ValidateMessagePack(payload); err != nil {
				t.Fatalf("refused: %v", err)
			}
		})
	}
}

func TestValidateMessagePackRefusesDeclaredSizesThePayloadCannotHold(t *testing.T) {
	cases := map[string][]byte{
		"array32 count in a map value": {0x81, 0xa1, 'a', mpArray32, 0xff, 0xff, 0xff, 0xff},
		"nested array32 headers":       nestedArrayHeaders(3000),
		"map32 count":                  {mpMap32, 0xff, 0xff, 0xff, 0xff},
		"map entries need two bytes":   {mpFixmapMin | 1, mpNil},
		"str32 length":                 {mpStr32, 0xff, 0xff, 0xff, 0xff},
		"bin32 length":                 {mpBin32, 0x7f, 0xff, 0xff, 0xff},
		"ext32 length":                 {mpExt32, 0x00, 0x00, 0x00, 0x05, 0x01},
		"fixstr past the end":          {mpFixstrMin | 5, 'a'},
		"truncated float64":            {mpFloat64, 0x00},
		"truncated length field":       {mpArray16, 0x01},
		"missing array element":        {mpFixarrayMin | 2, mpNil},
		"never-used type byte":         {0xc1},
		"empty payload":                {},
	}
	for name, payload := range cases {
		t.Run(name, func(t *testing.T) {
			err := ValidateMessagePack(payload)
			if !errors.Is(err, ErrMessagePackMalformed) {
				t.Fatalf("expected ErrMessagePackMalformed, got %v", err)
			}
		})
	}
}
