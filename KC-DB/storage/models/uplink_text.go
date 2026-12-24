package models

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"unicode/utf8"
)

// ErrInvalidUTF8 reports decoded text that is not valid UTF-8.
var ErrInvalidUTF8 = errors.New("decoded text is not valid UTF-8")

const (
	zeroRune        = '\x00'
	replacementRune = '\uFFFD'
)

// DecodedText is a decoded payload as stored: jsonb cannot hold a zero
// character, so the readable form replaces each with U+FFFD and Exact keeps
// the real text, set only when the payload has one.
type DecodedText struct {
	Readable []byte
	Exact    string
}

// SplitDecodedText returns the readable and the exact form of decoded JSON; a text that holds invalid UTF-8 is an error.
func SplitDecodedText(raw []byte) (DecodedText, error) {
	if !utf8.Valid(raw) {
		return DecodedText{}, ErrInvalidUTF8
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var value interface{}
	if err := decoder.Decode(&value); err != nil {
		return DecodedText{}, err
	}
	readable, changed := withoutZeroRunes(value)
	if !changed {
		return DecodedText{Readable: raw}, nil
	}
	text, err := json.Marshal(readable)
	if err != nil {
		return DecodedText{}, err
	}
	return DecodedText{Readable: text, Exact: string(raw)}, nil
}

func withoutZeroRunes(value interface{}) (interface{}, bool) {
	switch typed := value.(type) {
	case string:
		if !strings.ContainsRune(typed, zeroRune) {
			return typed, false
		}
		return strings.ReplaceAll(typed, string(zeroRune), string(replacementRune)), true
	case []interface{}:
		changed := false
		for i := range typed {
			var item bool
			typed[i], item = withoutZeroRunes(typed[i])
			changed = changed || item
		}
		return typed, changed
	case map[string]interface{}:
		changed := false
		cleaned := make(map[string]interface{}, len(typed))
		for key, item := range typed {
			cleanKey, keyChanged := withoutZeroRunes(key)
			cleanItem, itemChanged := withoutZeroRunes(item)
			cleaned[cleanKey.(string)] = cleanItem
			changed = changed || keyChanged || itemChanged
		}
		return cleaned, changed
	}
	return value, false
}

// DefinitionSnapshot is the payload definition and the calibration as of the
// first arrival of a transmission.
type DefinitionSnapshot struct {
	Blueprint   json.RawMessage
	Calibration json.RawMessage
}

// Columns renders the snapshot as the jsonb texts of the transmission record; nil is no definition.
func (d *DefinitionSnapshot) Columns() (definition, calibration *string) {
	if d == nil {
		return nil, nil
	}
	if len(d.Blueprint) > 0 {
		text := string(d.Blueprint)
		definition = &text
	}
	if len(d.Calibration) > 0 {
		text := string(d.Calibration)
		calibration = &text
	}
	return definition, calibration
}
