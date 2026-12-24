package blueprint

import (
	"errors"
	"fmt"

	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/jsonb"
)

// Every uplink interprets its blueprint again, so these limits bound what one uplink can cost.
const (
	// MaxSpecBytes is the largest blueprint that can be saved.
	MaxSpecBytes = 64 << 10
	// maxReadSpecBytes leaves room for the spaces the database adds to a stored blueprint.
	maxReadSpecBytes = 4 * MaxSpecBytes
	// maxFormatExpressionBytes counts a shared function once for every component that uses it.
	maxFormatExpressionBytes = MaxSpecBytes
)

const (
	detailFmtSpecBytes       = "%d bytes, at most %d"
	detailFmtExpressionBytes = "format %d: %d characters, at most %d"
)

// CheckSpecSize refuses a specification that is too large to save.
func CheckSpecSize(specJSON []byte) error {
	if !jsonb.Fits(specJSON, MaxSpecBytes) {
		return ErrSpecTooLarge
	}
	return nil
}

// ErrSpecRefused is the failure of a check for saving: the decoder would refuse the specification.
var ErrSpecRefused = errors.New("blueprint specification refused")

// CheckStructure is the part of the check for saving that needs no formula
// compiler; a path that stores a specification runs the bssci blueprint
// package's CheckForSave, which adds the formulas, and not this.
func CheckStructure(specJSON []byte) (*Spec, error) {
	if err := CheckSpecSize(specJSON); err != nil {
		return nil, err
	}
	parsed, err := ParseAndValidate(specJSON)
	if err == nil {
		err = parsed.CheckDefinition()
	}
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrSpecRefused, err)
	}
	return parsed, nil
}

// checkExpressionLength bounds the work of calculating one payload.
func (f *PayloadFormat) checkExpressionLength() error {
	total := 0
	for i := range f.Components {
		total += len(f.Components[i].Func) + len(f.Components[i].Condition)
	}
	for i := range f.Virtual {
		total += len(f.Virtual[i].Func) + len(f.Virtual[i].Condition)
	}
	if total > maxFormatExpressionBytes {
		return &ValidationError{
			Token:  ErrExpressionsTooLong,
			Detail: fmt.Sprintf(detailFmtExpressionBytes, f.FormatID, total, maxFormatExpressionBytes),
		}
	}
	return nil
}
