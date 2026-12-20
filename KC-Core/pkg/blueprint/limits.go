package blueprint

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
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
	exponentMarks            = "eE"
	detailFmtSpecBytes       = "%d bytes, at most %d"
	detailFmtExpressionBytes = "format %d: %d characters, at most %d"
)

// CheckSpecSize refuses a specification that is too large to save. The database returns numbers
// written out, 1e1000 as 1001 digits, so an exponent counts as the digits it stands for.
// Malformed JSON is left to the parser.
func CheckSpecSize(specJSON []byte) error {
	size := len(specJSON)
	tokens := json.NewDecoder(bytes.NewReader(specJSON))
	tokens.UseNumber()
	for size <= MaxSpecBytes {
		token, err := tokens.Token()
		if err != nil {
			return nil
		}
		if number, isNumber := token.(json.Number); isNumber {
			size += exponentDigits(number.String())
		}
	}
	return ErrSpecTooLarge
}

func exponentDigits(number string) int {
	mark := strings.IndexAny(number, exponentMarks)
	if mark < 0 {
		return 0
	}
	exponent, err := strconv.Atoi(number[mark+1:])
	if err != nil || exponent > MaxSpecBytes || exponent < -MaxSpecBytes {
		return MaxSpecBytes
	}
	return max(exponent, -exponent)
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
