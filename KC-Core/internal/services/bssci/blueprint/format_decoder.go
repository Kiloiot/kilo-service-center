package blueprint

import (
	"errors"
	"fmt"
	"math"
	"strconv"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/blueprint"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/numconv"
)

// payloadReading interprets one payload: first every input value is read, then the results are calculated.
type payloadReading struct {
	program *formatProgram
	cursor  payloadCursor
	values  operands
	inputs  map[string]interface{}
}

// decodePayload returns the visible values of a payload, keyed by component name.
func (p *formatProgram) decodePayload(payload []byte, calibration map[string]interface{}) (map[string]interface{}, error) {
	reading := payloadReading{
		program: p,
		cursor:  payloadCursor{payload: payload, littleEndian: p.format.LittleEndian},
		values: operands{
			components:   make(map[string]float64, len(p.components)),
			calibration:  calibration,
			payloadBytes: len(payload),
		},
		inputs: make(map[string]interface{}, len(p.components)),
	}
	if err := reading.readInputs(); err != nil {
		return nil, err
	}
	return reading.results()
}

func (r *payloadReading) readInputs() error {
	positioned := false
	for _, component := range r.program.components {
		positioned = positioned || component.Offset != nil
		met, err := conditionMet(component.Name, component.condition, r.values)
		if err != nil {
			return err
		}
		if !met {
			continue
		}
		if err := r.readInput(component); err != nil {
			return err
		}
	}
	if unused := r.cursor.remaining(); unused != 0 && !positioned {
		return &blueprint.DecodeError{
			Token:  blueprint.ErrPayloadSizeMismatch,
			Detail: fmt.Sprintf(errFmtPayloadBitsUnused, r.cursor.position, r.cursor.totalBits()),
		}
	}
	return nil
}

func (r *payloadReading) readInput(component componentProgram) error {
	if component.Offset != nil {
		r.cursor.position = *component.Offset
	}
	size := component.Size
	if size == blueprint.SizeRemaining {
		size = max(r.cursor.remaining(), 0)
		if component.Type == blueprint.FieldTypeString && size%bitsPerByte != 0 {
			return &blueprint.DecodeError{
				Token: blueprint.ErrPayloadSizeMismatch, Component: component.Name,
				Detail: fmt.Sprintf(errFmtPayloadBitsPartial, size),
			}
		}
	}
	if size > r.cursor.remaining() {
		return &blueprint.DecodeError{
			Token: blueprint.ErrPayloadTooShort, Component: component.Name,
			Detail: fmt.Sprintf(errFmtPayloadBitsShort, size, r.cursor.position, r.cursor.totalBits()),
		}
	}
	if r.cursor.readBits+size > maxReadBits {
		return &blueprint.DecodeError{
			Token: blueprint.ErrPayloadReadLimit, Component: component.Name,
			Detail: fmt.Sprintf(errFmtPayloadBitsRead, maxReadBits),
		}
	}
	value := r.cursor.read(component.Type, size)
	if r.cursor.notUTF8 {
		return &blueprint.DecodeError{Token: blueprint.ErrTypeConversionFailed, Component: component.Name, Detail: errFmtTextNotUTF8}
	}
	r.inputs[component.Name] = value
	if number, isNumber := inputNumber(value); isNumber {
		r.values.components[component.Name] = number
	}
	return nil
}

// results applies the functions and leaves out hidden components and values that have no result.
func (r *payloadReading) results() (map[string]interface{}, error) {
	decoded := make(map[string]interface{}, len(r.inputs)+len(r.program.virtual))
	for _, component := range r.program.components {
		input, present := r.inputs[component.Name]
		if !present || component.Hidden {
			continue
		}
		value, err := r.componentResult(component, input)
		if err != nil {
			return nil, err
		}
		if value != nil {
			decoded[component.Name] = value
		}
	}
	for _, virtual := range r.program.virtual {
		met, err := conditionMet(virtual.name, virtual.condition, r.values)
		if err != nil {
			return nil, err
		}
		if !met {
			continue
		}
		value, hasResult, err := evaluateNumber(virtual.name, virtual.function, r.values)
		if err != nil {
			return nil, err
		}
		if hasResult {
			decoded[virtual.name] = value
		}
	}
	return decoded, nil
}

// componentResult returns nil when the value has no number, such as a division by zero.
func (r *payloadReading) componentResult(component componentProgram, input interface{}) (interface{}, error) {
	number, isNumber := inputNumber(input)
	if !isNumber {
		if component.Numeric() {
			return nil, nil
		}
		return input, nil
	}
	adjusted, changed, err := applyAdjustments(component.PayloadComponent, number, r.values.calibration)
	if err != nil {
		return nil, err
	}
	if component.function != nil {
		values := r.values
		values.current = adjusted
		result, hasResult, err := evaluateNumber(component.Name, component.function, values)
		if err != nil || !hasResult {
			return nil, err
		}
		adjusted, changed = result, true
	}
	value := input
	if changed {
		if !isFinite(adjusted) {
			return nil, nil
		}
		value = adjusted
	}
	if mapped, found := component.Enum[enumKey(value)]; found {
		return mapped, nil
	}
	return value, nil
}

// applyAdjustments applies scale, bias and the calibration factor, which blueprints may use instead of a function.
func applyAdjustments(
	component *blueprint.PayloadComponent, number float64, calibration map[string]interface{},
) (adjusted float64, changed bool, err error) {
	adjusted = number
	if component.Scale != 0 {
		adjusted *= component.Scale
		changed = true
	}
	if component.Bias != 0 {
		adjusted += component.Bias
		changed = true
	}
	if component.Calibration == "" {
		return adjusted, changed, nil
	}
	factor, err := calibrationNumber(component.Calibration, calibration)
	if err != nil {
		return 0, false, failedExpression(component.Name, err)
	}
	return adjusted * factor, true, nil
}

// conditionMet reports whether a component is part of the payload; a condition without a result is not met.
func conditionMet(name string, condition expression, values operands) (bool, error) {
	if condition == nil {
		return true, nil
	}
	result, hasResult, err := evaluateNumber(name, condition, values)
	return hasResult && result != 0, err
}

// evaluateNumber reports hasResult false when an operand is absent or the result is no finite number.
func evaluateNumber(name string, parsed expression, values operands) (result float64, hasResult bool, err error) {
	result, err = parsed.evaluate(values)
	if errors.Is(err, errAbsentOperand) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, failedExpression(name, err)
	}
	return result, isFinite(result), nil
}

func failedExpression(name string, err error) error {
	var decodeError *blueprint.DecodeError
	if errors.As(err, &decodeError) {
		return &blueprint.DecodeError{Token: decodeError.Token, Component: name, Detail: decodeError.Detail}
	}
	return &blueprint.DecodeError{Token: blueprint.ErrExpressionEvalFailed, Component: name, Detail: err.Error()}
}

// inputNumber is the value expressions see; booleans count as 1 and 0.
func inputNumber(input interface{}) (float64, bool) {
	if flag, isFlag := input.(bool); isFlag {
		return truth(flag), true
	}
	number, isNumber := numconv.ToFloat64(input)
	return number, isNumber && isFinite(number)
}

func isFinite(number float64) bool {
	return !math.IsNaN(number) && !math.IsInf(number, 0)
}

// enumKey writes a value the way blueprints name it in an enum map.
func enumKey(value interface{}) string {
	if number, isFloat := value.(float64); isFloat {
		return strconv.FormatFloat(number, 'f', -1, floatBits)
	}
	return fmt.Sprint(value)
}
