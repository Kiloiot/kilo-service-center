package blueprint

import (
	"fmt"
	"regexp"
)

// SizeRemaining lets the last component take the rest of the payload (AL 1.1.0 section 2.2.7).
const SizeRemaining = -1

const (
	maxNumberBits = 64
	bitsPerByte   = 8
)

// Sizes of the IEEE 754 formats a float component can have (AL 1.1.0 Table 14).
const (
	FloatBitsHalf   = 16
	FloatBitsSingle = 32
	FloatBitsDouble = 64
)

const (
	detailFmtComponentSize      = "component %q: size %d does not fit type %q"
	detailFmtComponentSizeOpen  = "component %q: size -1 needs the last component and type string or binary"
	detailFmtComponentType      = "component %q: type %q"
	detailFmtComponentOffset    = "component %q: offset %d"
	detailFmtComponentNameTwice = "name %q is used twice in format %d"
	detailFmtComponentName      = "name %q in format %d"
	detailFmtMissingFormatID    = "format at position %d"
)

// fieldType holds the size rules of one component data type (AL 1.1.0 Table 14).
type fieldType struct {
	fits      func(bits int) bool
	openEnded bool
	numeric   bool
}

var fieldTypes = map[string]fieldType{
	FieldTypeUint:   {fits: fitsNumber, numeric: true},
	FieldTypeInt:    {fits: fitsNumber, numeric: true},
	FieldTypeEnum:   {fits: fitsNumber, numeric: true},
	FieldTypeBool:   {fits: fitsAny, numeric: true},
	FieldTypeFloat:  {fits: fitsFloat, numeric: true},
	FieldTypeString: {fits: fitsBytes, openEnded: true},
	FieldTypeBinary: {fits: fitsAny, openEnded: true},
	FieldTypeBytes:  {fits: fitsAny, openEnded: true},
}

func fitsAny(bits int) bool    { return bits > 0 }
func fitsNumber(bits int) bool { return bits > 0 && bits <= maxNumberBits }
func fitsBytes(bits int) bool  { return bits > 0 && bits%bitsPerByte == 0 }
func fitsFloat(bits int) bool {
	return bits == FloatBitsHalf || bits == FloatBitsSingle || bits == FloatBitsDouble
}

// Numeric reports whether expressions may use the component as a variable (AL 1.1.0 section 2.2.11).
func (c *PayloadComponent) Numeric() bool {
	return fieldTypes[c.Type].numeric
}

// CheckLayout verifies everything the interpretation of a payload depends on.
func (f *PayloadFormat) CheckLayout() error {
	names := make(map[string]struct{}, len(f.Components)+len(f.Virtual))
	for i := range f.Components {
		component := &f.Components[i]
		if err := f.claimName(names, component.Name); err != nil {
			return err
		}
		if err := component.checkSize(i == len(f.Components)-1); err != nil {
			return err
		}
	}
	for i := range f.Virtual {
		if err := f.claimName(names, f.Virtual[i].Name); err != nil {
			return err
		}
	}
	return f.checkExpressionLength()
}

func (f *PayloadFormat) claimName(names map[string]struct{}, name string) error {
	if _, taken := names[name]; taken {
		return &ValidationError{Token: ErrDuplicateComponentName, Detail: fmt.Sprintf(detailFmtComponentNameTwice, name, f.FormatID)}
	}
	names[name] = struct{}{}
	return nil
}

func (c *PayloadComponent) checkSize(last bool) error {
	if c.Offset != nil && *c.Offset < 0 {
		return &ValidationError{Token: ErrInvalidBitOffset, Detail: fmt.Sprintf(detailFmtComponentOffset, c.Name, *c.Offset)}
	}
	rules, known := fieldTypes[c.Type]
	if !known {
		return &ValidationError{Token: ErrInvalidFieldType, Detail: fmt.Sprintf(detailFmtComponentType, c.Name, c.Type)}
	}
	if c.Size == SizeRemaining {
		if last && rules.openEnded {
			return nil
		}
		return &ValidationError{Token: ErrInvalidBitSize, Detail: fmt.Sprintf(detailFmtComponentSizeOpen, c.Name)}
	}
	if !rules.fits(c.Size) {
		return &ValidationError{Token: ErrInvalidBitSize, Detail: fmt.Sprintf(detailFmtComponentSize, c.Name, c.Size, c.Type)}
	}
	return nil
}

var componentNamePattern = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9_]*$`)

// CheckDefinition verifies a blueprint that is about to be pinned to an endpoint: beside the layout of every format
// it requires the keys and names the specification demands, which decoding of older blueprints tolerates.
func (s *Spec) CheckDefinition() error {
	for _, formats := range [][]PayloadFormat{s.Uplink, s.Downlink} {
		for i := range formats {
			if err := formats[i].checkDefinition(i); err != nil {
				return err
			}
		}
	}
	return nil
}

func (f *PayloadFormat) checkDefinition(position int) error {
	if !f.hasID {
		return &ValidationError{Token: ErrMissingFormatID, Detail: fmt.Sprintf(detailFmtMissingFormatID, position)}
	}
	if _, err := f.CryptoMode(); err != nil {
		return err
	}
	for i := range f.Components {
		if err := f.checkName(f.Components[i].Name); err != nil {
			return err
		}
	}
	for i := range f.Virtual {
		if err := f.checkName(f.Virtual[i].Name); err != nil {
			return err
		}
	}
	return f.CheckLayout()
}

func (f *PayloadFormat) checkName(name string) error {
	if componentNamePattern.MatchString(name) {
		return nil
	}
	return &ValidationError{Token: ErrInvalidComponentName, Detail: fmt.Sprintf(detailFmtComponentName, name, f.FormatID)}
}
