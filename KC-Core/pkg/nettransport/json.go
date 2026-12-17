package nettransport

const (
	jsonQuote       = '"'
	jsonEscape      = '\\'
	jsonObjectOpen  = '{'
	jsonObjectClose = '}'
	jsonArrayOpen   = '['
	jsonArrayClose  = ']'
	jsonSeparator   = ','
	jsonNullStart   = 'n'
)

// jsonInsignificant are the bytes that never start a value: whitespace and the key separator.
var jsonInsignificant = map[byte]bool{' ': true, '\t': true, '\n': true, '\r': true, ':': true}

// ValidateJSON must run before unmarshalling a peer's JSON payload into
// interface values: it refuses a payload whose structure exceeds the limits a
// MIOTY message stays within, before the decoder allocates per value. Syntax is
// left to the decoder.
func ValidateJSON(payload []byte) error {
	s := jsonScanner{}
	for _, c := range payload {
		if err := s.scan(c); err != nil {
			return err
		}
	}
	return nil
}

type jsonScanner struct {
	budget   structureBudget
	depth    int
	inString bool
	escaped  bool
	// awaitingFirst is set while the innermost container has no element yet.
	awaitingFirst bool
}

func (s *jsonScanner) scan(c byte) error {
	if s.inString {
		s.scanString(c)
		return nil
	}
	if jsonInsignificant[c] {
		return nil
	}
	if s.awaitingFirst && c != jsonObjectClose && c != jsonArrayClose {
		s.awaitingFirst = false
		if err := s.budget.addElements(1); err != nil {
			return err
		}
	}
	switch c {
	case jsonQuote:
		s.inString = true
	case jsonObjectOpen, jsonArrayOpen:
		s.depth++
		if s.depth > MaxPayloadDepth {
			return tooDeep()
		}
		s.awaitingFirst = true
		return s.budget.addHeavy()
	case jsonObjectClose, jsonArrayClose:
		s.depth--
		s.awaitingFirst = false
	case jsonSeparator:
		return s.budget.addElements(1)
	case jsonNullStart:
		return s.budget.addHeavy()
	}
	return nil
}

func (s *jsonScanner) scanString(c byte) {
	switch {
	case s.escaped:
		s.escaped = false
	case c == jsonEscape:
		s.escaped = true
	case c == jsonQuote:
		s.inString = false
	}
}
