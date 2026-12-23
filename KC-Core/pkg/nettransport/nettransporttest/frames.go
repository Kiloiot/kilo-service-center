// Package nettransporttest builds frames that test the payload structure
// limits of the BSSCI and SCACI decoders.
package nettransporttest

import (
	"bytes"
	"encoding/binary"
)

// AmplifyingFrameSize is the frame size the amplifying shapes fill.
const AmplifyingFrameSize = 1 << 20

const (
	mpFixmapOne   = 0x81
	mpEmptyFixmap = 0x80
	mpEmptyFixstr = 0xa0
	mpFixstrOne   = 0xa1
	mpNil         = 0xc0
	mpArray32     = 0xdd
	mpMap32       = 0xdf
	countWidth    = 4
	wrapperKey    = 'a'
)

// AmplifyingMessagePackFrames returns MessagePack maps of about
// AmplifyingFrameSize bytes whose cheap elements each decode into a Go value
// many times their wire size.
func AmplifyingMessagePackFrames() map[string][]byte {
	return map[string][]byte{
		"array of {\"\":nil} maps": wrapped(array(mpArray32, []byte{mpFixmapOne, mpEmptyFixstr, mpNil})),
		"array of empty maps":      wrapped(array(mpArray32, []byte{mpEmptyFixmap})),
		"flat map of \"\":nil":     array(mpMap32, []byte{mpEmptyFixstr, mpNil}),
		"array of nil":             wrapped(array(mpArray32, []byte{mpNil})),
	}
}

// AmplifyingJSONFrames returns the JSON forms of the amplifying shapes.
func AmplifyingJSONFrames() map[string][]byte {
	return map[string][]byte{
		"array of {\"\":null} objects": jsonWrapped([]byte(`{"":null},`)),
		"array of empty objects":       jsonWrapped([]byte(`{},`)),
		"array of null":                jsonWrapped([]byte(`null,`)),
	}
}

func wrapped(value []byte) []byte {
	return append([]byte{mpFixmapOne, mpFixstrOne, wrapperKey}, value...)
}

// array repeats element after a 32-bit count header so the result fills the frame.
func array(header byte, element []byte) []byte {
	count := (AmplifyingFrameSize - 16) / len(element)
	buf := make([]byte, 1+countWidth, 1+countWidth+count*len(element))
	buf[0] = header
	binary.BigEndian.PutUint32(buf[1:], uint32(count)) //nolint:gosec // count is below AmplifyingFrameSize
	return append(buf, bytes.Repeat(element, count)...)
}

func jsonWrapped(element []byte) []byte {
	count := (AmplifyingFrameSize - 16) / len(element)
	body := bytes.TrimSuffix(bytes.Repeat(element, count), []byte(","))
	return append(append([]byte(`{"a":[`), body...), []byte(`]}`)...)
}
