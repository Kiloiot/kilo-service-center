package nettransport

import "fmt"

// MaxPayloadDepth bounds container nesting; MIOTY messages nest a few levels at most.
const MaxPayloadDepth = 32

// MaxPayloadElements bounds array items plus map entries per frame: ten times a full ulData (6,389, BSSCI §5.10.1) and a 320-payload dlDataQue batch (SCACI §3.10.1).
const MaxPayloadElements = 1 << 16

// MaxPayloadHeavyValues bounds containers plus nils per frame, the values that decode into a heap object each; a dlDataQue batch of m payloads needs m+3.
const MaxPayloadHeavyValues = 1 << 10

// structureBudget counts the decoded values a frame costs, so a cheap wire
// encoding cannot make the decoder allocate many times the frame size.
type structureBudget struct {
	elements int
	heavy    int
}

func (b *structureBudget) addContainer(entries int) error {
	if err := b.addElements(entries); err != nil {
		return err
	}
	return b.addHeavy()
}

func (b *structureBudget) addElements(n int) error {
	b.elements += n
	if b.elements > MaxPayloadElements {
		return fmt.Errorf(errFmtPayloadTooManyElements, ErrPayloadStructureTooLarge, MaxPayloadElements)
	}
	return nil
}

func (b *structureBudget) addHeavy() error {
	b.heavy++
	if b.heavy > MaxPayloadHeavyValues {
		return fmt.Errorf(errFmtPayloadTooManyHeavyValues, ErrPayloadStructureTooLarge, MaxPayloadHeavyValues)
	}
	return nil
}

func tooDeep() error {
	return fmt.Errorf(errFmtPayloadTooDeep, ErrPayloadStructureTooLarge, MaxPayloadDepth)
}
