package blueprint

import (
	"bytes"
	"math"
	"unicode/utf8"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/blueprint"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/mioty"
)

const bitsPerByte = 8

// maxReadBits bounds what components that read the same bits again can add to one uplink.
const maxReadBits = 8 * mioty.MaxULUserDataBytes * bitsPerByte

// IEEE 754 half precision layout.
const (
	halfFractionBits  = 10
	halfExponentMax   = 0x1F
	halfExponentBias  = 15
	halfFractionMask  = 1<<halfFractionBits - 1
	halfSignBit       = 15
	stringPaddingByte = "\x00"
)

// payloadCursor reads components from the bit stream of a payload (AL 1.1.0 section 2.2.10).
type payloadCursor struct {
	payload      []byte
	littleEndian bool
	position     int
	readBits     int
	notUTF8      bool
}

func (c *payloadCursor) totalBits() int {
	return len(c.payload) * bitsPerByte
}

func (c *payloadCursor) remaining() int {
	return c.totalBits() - c.position
}

// read returns the input value of a component and moves past its bits.
func (c *payloadCursor) read(fieldType string, size int) interface{} {
	start := c.position
	c.position += size
	c.readBits += size
	if readField, known := fieldReaders[fieldType]; known {
		return readField(c, start, size)
	}
	return nil
}

var fieldReaders = map[string]func(c *payloadCursor, start, size int) interface{}{
	blueprint.FieldTypeUint:   func(c *payloadCursor, start, size int) interface{} { return c.unsigned(start, size) },
	blueprint.FieldTypeEnum:   func(c *payloadCursor, start, size int) interface{} { return c.unsigned(start, size) },
	blueprint.FieldTypeInt:    func(c *payloadCursor, start, size int) interface{} { return c.signed(start, size) },
	blueprint.FieldTypeFloat:  func(c *payloadCursor, start, size int) interface{} { return c.float(start, size) },
	blueprint.FieldTypeBool:   func(c *payloadCursor, start, size int) interface{} { return c.boolean(start, size) },
	blueprint.FieldTypeString: func(c *payloadCursor, start, size int) interface{} { return c.text(start, size) },
	blueprint.FieldTypeBinary: func(c *payloadCursor, start, size int) interface{} { return c.bytes(start, size) },
	blueprint.FieldTypeBytes:  func(c *payloadCursor, start, size int) interface{} { return c.bytes(start, size) },
}

// bit returns one bit of the stream: each byte gives its most significant bit first in big endian
// and its least significant bit first in little endian.
func (c *payloadCursor) bit(index int) uint64 {
	shift := index % bitsPerByte
	if !c.littleEndian {
		shift = bitsPerByte - 1 - shift
	}
	return uint64(c.payload[index/bitsPerByte]>>shift) & 1
}

func (c *payloadCursor) unsigned(start, size int) uint64 {
	var value uint64
	for i := 0; i < size; i++ {
		if c.littleEndian {
			value |= c.bit(start+i) << i
			continue
		}
		value = value<<1 | c.bit(start+i)
	}
	return value
}

func (c *payloadCursor) signed(start, size int) int64 {
	unused := integerBits - size
	return int64(c.unsigned(start, size)<<unused) >> unused //nolint:gosec // G115: two's complement sign extension
}

func (c *payloadCursor) float(start, size int) float64 {
	bits := c.unsigned(start, size)
	switch size {
	case blueprint.FloatBitsHalf:
		return halfFloat(bits)
	case blueprint.FloatBitsSingle:
		return float64(math.Float32frombits(uint32(bits))) //nolint:gosec // G115: size is 32 bit here
	default:
		return math.Float64frombits(bits)
	}
}

func (c *payloadCursor) boolean(start, size int) bool {
	for i := 0; i < size; i++ {
		if c.bit(start+i) != 0 {
			return true
		}
	}
	return false
}

// bytes keeps the stream order; a partial most significant byte is padded with zero bits.
func (c *payloadCursor) bytes(start, size int) []byte {
	result := make([]byte, (size+bitsPerByte-1)/bitsPerByte)
	padding := 0
	if !c.littleEndian {
		padding = len(result)*bitsPerByte - size
	}
	for i := 0; i < size; i++ {
		if c.bit(start+i) == 0 {
			continue
		}
		target := i + padding
		shift := target % bitsPerByte
		if !c.littleEndian {
			shift = bitsPerByte - 1 - shift
		}
		result[target/bitsPerByte] |= 1 << shift
	}
	return result
}

// storableText drops the trailing zero padding and keeps every other byte exactly; a text that is not UTF-8 is refused.
func storableText(raw []byte) (string, bool) {
	trimmed := bytes.TrimRight(raw, stringPaddingByte)
	return string(trimmed), utf8.Valid(trimmed)
}

func (c *payloadCursor) text(start, size int) interface{} {
	text, valid := storableText(c.bytes(start, size))
	c.notUTF8 = c.notUTF8 || !valid
	return text
}

func halfFloat(bits uint64) float64 {
	fraction := float64(bits & halfFractionMask)
	exponent := int(bits>>halfFractionBits) & halfExponentMax
	magnitude := 0.0
	switch {
	case exponent == halfExponentMax && fraction != 0:
		return math.NaN()
	case exponent == halfExponentMax:
		magnitude = math.Inf(1)
	case exponent == 0:
		magnitude = math.Ldexp(fraction, 1-halfExponentBias-halfFractionBits)
	default:
		magnitude = math.Ldexp(fraction+(1<<halfFractionBits), exponent-halfExponentBias-halfFractionBits)
	}
	if bits>>halfSignBit != 0 {
		return -magnitude
	}
	return magnitude
}
