package blueprint

import (
	"fmt"
	"strconv"
	"strings"
)

type tokenKind int

const (
	tokenEnd tokenKind = iota
	tokenNumber
	tokenName
	tokenCurrent
	tokenComponent
	tokenCalibration
	tokenSymbol
)

type token struct {
	kind   tokenKind
	text   string
	number float64
	pos    int
}

const (
	referencePrefix   = '$'
	calibrationPrefix = "calibration."
	hexPrefixLower    = "0x"
	hexPrefixUpper    = "0X"
	hexPrefixLength   = len(hexPrefixLower)
	radixHex          = 16
	radixOctal        = 8
	radixDecimal      = 10
	integerBits       = 64
	floatBits         = 64
)

// expressionSymbols lists operators and punctuation, longest first so "<<" is not read as two "<".
var expressionSymbols = []string{
	"&&", "||", "==", "!=", "<=", ">=", "<<", ">>",
	"+", "-", "*", "/", "%", "<", ">", "!", "~", "&", "|", "^", "(", ")", ",",
}

// tokenizeExpression splits a func or condition expression (AL 1.1.0 sections 2.2.11 to 2.2.15).
func tokenizeExpression(text string) ([]token, error) {
	var tokens []token
	for pos := 0; pos < len(text); {
		if isSpace(text[pos]) {
			pos++
			continue
		}
		next, length, err := scanToken(text[pos:])
		if err != nil {
			return nil, fmt.Errorf(errFmtAtPosition, err, pos)
		}
		next.pos = pos
		tokens = append(tokens, next)
		pos += length
	}
	return append(tokens, token{kind: tokenEnd, pos: len(text)}), nil
}

func scanToken(text string) (token, int, error) {
	first := text[0]
	switch {
	case first == referencePrefix:
		next, length := scanReference(text)
		return next, length, nil
	case isDigit(first) || first == '.':
		return scanNumber(text)
	case isLetter(first):
		length := scanWhile(text, isNameChar)
		return token{kind: tokenName, text: text[:length]}, length, nil
	}
	for _, symbol := range expressionSymbols {
		if strings.HasPrefix(text, symbol) {
			return token{kind: tokenSymbol, text: symbol}, len(symbol), nil
		}
	}
	return token{}, 0, fmt.Errorf(errFmtUnexpectedCharacter, first)
}

func scanReference(text string) (token, int) {
	body := text[1:]
	if strings.HasPrefix(body, calibrationPrefix) {
		key := body[len(calibrationPrefix):]
		if length := scanWhile(key, isNameChar); length > 0 {
			return token{kind: tokenCalibration, text: key[:length]}, 1 + len(calibrationPrefix) + length
		}
	}
	if body == "" || !isLetter(body[0]) {
		return token{kind: tokenCurrent}, 1
	}
	length := scanWhile(body, isNameChar)
	return token{kind: tokenComponent, text: body[:length]}, 1 + length
}

func scanNumber(text string) (token, int, error) {
	length, isFloat := numberLength(text)
	literal := text[:length]
	if length < len(text) && (isNameChar(text[length]) || text[length] == '.') {
		return token{}, 0, fmt.Errorf(errFmtInvalidNumber, text[:length+1])
	}
	value, err := numberValue(literal, isFloat)
	if err != nil {
		return token{}, 0, fmt.Errorf(errFmtInvalidNumber, literal)
	}
	return token{kind: tokenNumber, text: literal, number: value}, length, nil
}

// numberLength measures a literal and tells a floating point one from an integer.
func numberLength(text string) (length int, isFloat bool) {
	if isHexLiteral(text) {
		return hexPrefixLength + scanWhile(text[hexPrefixLength:], isHexDigit), false
	}
	length = scanWhile(text, isDigit)
	if length < len(text) && text[length] == '.' {
		length++
		length += scanWhile(text[length:], isDigit)
		isFloat = true
	}
	if length < len(text) && (text[length] == 'e' || text[length] == 'E') {
		length++
		if length < len(text) && (text[length] == '+' || text[length] == '-') {
			length++
		}
		length += scanWhile(text[length:], isDigit)
		isFloat = true
	}
	return length, isFloat
}

func numberValue(literal string, isFloat bool) (float64, error) {
	if isFloat {
		return strconv.ParseFloat(literal, floatBits)
	}
	digits, radix := literal, radixDecimal
	switch {
	case isHexLiteral(literal):
		digits, radix = literal[hexPrefixLength:], radixHex
	case len(literal) > 1 && literal[0] == '0':
		digits, radix = literal[1:], radixOctal
	}
	value, err := strconv.ParseUint(digits, radix, integerBits)
	return float64(value), err
}

func isHexLiteral(text string) bool {
	return strings.HasPrefix(text, hexPrefixLower) || strings.HasPrefix(text, hexPrefixUpper)
}

func scanWhile(text string, accepts func(byte) bool) int {
	length := 0
	for length < len(text) && accepts(text[length]) {
		length++
	}
	return length
}

func isSpace(c byte) bool    { return c == ' ' || c == '\t' || c == '\n' || c == '\r' }
func isDigit(c byte) bool    { return c >= '0' && c <= '9' }
func isLetter(c byte) bool   { return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') }
func isNameChar(c byte) bool { return isLetter(c) || isDigit(c) || c == '_' }
func isHexDigit(c byte) bool {
	return isDigit(c) || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
}
