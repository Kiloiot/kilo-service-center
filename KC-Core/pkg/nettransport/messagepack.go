package nettransport

import (
	"encoding/binary"
	"fmt"
)

const (
	mpPositiveFixintMax = 0x7f
	mpFixmapMin         = 0x80
	mpFixmapMax         = 0x8f
	mpFixarrayMin       = 0x90
	mpFixarrayMax       = 0x9f
	mpFixstrMin         = 0xa0
	mpFixstrMax         = 0xbf
	mpNil               = 0xc0
	mpNeverUsed         = 0xc1
	mpFalse             = 0xc2
	mpTrue              = 0xc3
	mpBin8              = 0xc4
	mpBin16             = 0xc5
	mpBin32             = 0xc6
	mpExt8              = 0xc7
	mpExt16             = 0xc8
	mpExt32             = 0xc9
	mpFloat32           = 0xca
	mpFloat64           = 0xcb
	mpUint8             = 0xcc
	mpUint16            = 0xcd
	mpUint32            = 0xce
	mpUint64            = 0xcf
	mpInt8              = 0xd0
	mpInt16             = 0xd1
	mpInt32             = 0xd2
	mpInt64             = 0xd3
	mpFixext1           = 0xd4
	mpFixext2           = 0xd5
	mpFixext4           = 0xd6
	mpFixext8           = 0xd7
	mpFixext16          = 0xd8
	mpStr8              = 0xd9
	mpStr16             = 0xda
	mpStr32             = 0xdb
	mpArray16           = 0xdc
	mpArray32           = 0xdd
	mpMap16             = 0xde
	mpMap32             = 0xdf
	mpFixcountMask      = 0x0f
	mpFixstrLenMask     = 0x1f
	mpExtTypeSize       = 1
	mpMapEntrySize      = 2
	mpLength16Width     = 2
)

// mpFixedSize: fixext sizes include the one-byte extension type.
var mpFixedSize = map[byte]int{
	mpFloat32: 4, mpFloat64: 8,
	mpUint8: 1, mpUint16: 2, mpUint32: 4, mpUint64: 8,
	mpInt8: 1, mpInt16: 2, mpInt32: 4, mpInt64: 8,
	mpFixext1: 2, mpFixext2: 3, mpFixext4: 5, mpFixext8: 9, mpFixext16: 17,
}

var mpLengthPrefixed = map[byte]struct{ width, extra int }{
	mpStr8: {1, 0}, mpStr16: {2, 0}, mpStr32: {4, 0},
	mpBin8: {1, 0}, mpBin16: {2, 0}, mpBin32: {4, 0},
	mpExt8: {1, mpExtTypeSize}, mpExt16: {2, mpExtTypeSize}, mpExt32: {4, mpExtTypeSize},
}

var mpContainerWidth = map[byte]struct {
	width int
	isMap bool
}{
	mpArray16: {2, false}, mpArray32: {4, false},
	mpMap16: {2, true}, mpMap32: {4, true},
}

// ValidateMessagePack must run before unmarshalling a peer's payload: msgpack decoders preallocate by declared count.
func ValidateMessagePack(payload []byte) error {
	v := mpValidator{buf: payload}
	pending := []int{1}
	for len(pending) > 0 {
		top := len(pending) - 1
		if pending[top] == 0 {
			pending = pending[:top]
			continue
		}
		pending[top]--
		count, err := v.next()
		if err != nil {
			return err
		}
		if count == 0 {
			continue
		}
		if len(pending) > MaxPayloadDepth {
			return tooDeep()
		}
		pending = append(pending, count)
	}
	return nil
}

type mpValidator struct {
	buf    []byte
	pos    int
	budget structureBudget
}

func (v *mpValidator) remaining() int { return len(v.buf) - v.pos }

// next returns how many nested values a container announces, 0 for scalars.
func (v *mpValidator) next() (int, error) {
	if v.remaining() < 1 {
		return 0, v.truncated()
	}
	b := v.buf[v.pos]
	v.pos++
	switch {
	case b <= mpPositiveFixintMax, b > mpMap32, b == mpFalse, b == mpTrue:
		return 0, nil
	case b == mpNil:
		return 0, v.budget.addHeavy()
	case b >= mpFixmapMin && b <= mpFixmapMax:
		return v.container(int(b&mpFixcountMask), true)
	case b >= mpFixarrayMin && b <= mpFixarrayMax:
		return v.container(int(b&mpFixcountMask), false)
	case b >= mpFixstrMin && b <= mpFixstrMax:
		return 0, v.skip(int(b & mpFixstrLenMask))
	case b == mpNeverUsed:
		return 0, fmt.Errorf(errFmtMessagePackInvalidType, ErrMessagePackMalformed, b, v.pos-1)
	}
	if size, ok := mpFixedSize[b]; ok {
		return 0, v.skip(size)
	}
	if lp, ok := mpLengthPrefixed[b]; ok {
		n, err := v.readLength(lp.width)
		if err != nil {
			return 0, err
		}
		return 0, v.skip(n + lp.extra)
	}
	cw := mpContainerWidth[b]
	n, err := v.readLength(cw.width)
	if err != nil {
		return 0, err
	}
	return v.container(n, cw.isMap)
}

// container: every element takes at least one byte, a map entry two.
func (v *mpValidator) container(count int, isMap bool) (int, error) {
	values := count
	if isMap {
		values = count * mpMapEntrySize
	}
	if values > v.remaining() {
		return 0, fmt.Errorf(errFmtMessagePackCountExceeds, ErrMessagePackMalformed, count, v.remaining())
	}
	return values, v.budget.addContainer(count)
}

func (v *mpValidator) readLength(width int) (int, error) {
	if v.remaining() < width {
		return 0, v.truncated()
	}
	raw := v.buf[v.pos : v.pos+width]
	v.pos += width
	switch width {
	case 1:
		return int(raw[0]), nil
	case mpLength16Width:
		return int(binary.BigEndian.Uint16(raw)), nil
	default:
		return int(binary.BigEndian.Uint32(raw)), nil
	}
}

func (v *mpValidator) skip(n int) error {
	if n > v.remaining() {
		return fmt.Errorf(errFmtMessagePackLengthExceeds, ErrMessagePackMalformed, n, v.remaining())
	}
	v.pos += n
	return nil
}

func (v *mpValidator) truncated() error {
	return fmt.Errorf(errFmtMessagePackTruncated, ErrMessagePackMalformed, v.pos)
}
