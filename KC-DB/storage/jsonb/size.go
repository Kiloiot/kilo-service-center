// Package jsonb knows how the database stores a JSON document.
package jsonb

import (
	"bytes"
	"encoding/json"
	"strconv"
	"strings"
)

const exponentMarks = "eE"

// Fits reports whether a document stays within limit bytes once stored. The database returns
// numbers written out, 1e1000 as 1001 digits, so an exponent counts as the digits it stands for.
// Malformed JSON within the limit is left to the parser.
func Fits(document []byte, limit int) bool {
	size := len(document)
	tokens := json.NewDecoder(bytes.NewReader(document))
	tokens.UseNumber()
	for size <= limit {
		token, err := tokens.Token()
		if err != nil {
			return true
		}
		if number, isNumber := token.(json.Number); isNumber {
			size += min(exponentDigits(number.String()), limit+1)
		}
	}
	return false
}

func exponentDigits(number string) int {
	mark := strings.IndexAny(number, exponentMarks)
	if mark < 0 {
		return 0
	}
	digits, err := strconv.ParseUint(strings.TrimLeft(number[mark+1:], "+-"), 10, strconv.IntSize-1)
	if err != nil {
		return 1<<(strconv.IntSize-1) - 1
	}
	return int(digits)
}
