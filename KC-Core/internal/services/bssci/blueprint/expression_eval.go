package blueprint

import (
	"fmt"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/blueprint"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/numconv"
)

// operands holds the values one payload gives to the variables of an expression.
type operands struct {
	// current is the input value of the enclosing component.
	current float64
	// components holds the input values of the components present in the payload.
	components   map[string]float64
	calibration  map[string]interface{}
	payloadBytes int
}

// expression is a parsed func or condition.
type expression interface {
	evaluate(values operands) (float64, error)
}

type (
	constantExpression    float64
	currentExpression     struct{}
	payloadSizeExpression struct{}
	componentExpression   string
	calibrationExpression string

	infixExpression struct {
		apply       func(left, right float64) float64
		left, right expression
	}

	// logicalExpression skips its right side once the left one equals decidedBy.
	logicalExpression struct {
		decidedBy   bool
		left, right expression
	}

	callExpression struct {
		apply     func(arguments []float64) float64
		arguments []expression
	}
)

func (e constantExpression) evaluate(operands) (float64, error) {
	return float64(e), nil
}

func (currentExpression) evaluate(values operands) (float64, error) {
	return values.current, nil
}

func (payloadSizeExpression) evaluate(values operands) (float64, error) {
	return float64(values.payloadBytes), nil
}

func (e componentExpression) evaluate(values operands) (float64, error) {
	value, present := values.components[string(e)]
	if !present {
		return 0, errAbsentOperand
	}
	return value, nil
}

func (e calibrationExpression) evaluate(values operands) (float64, error) {
	return calibrationNumber(string(e), values.calibration)
}

func (e infixExpression) evaluate(values operands) (float64, error) {
	left, err := e.left.evaluate(values)
	if err != nil {
		return 0, err
	}
	right, err := e.right.evaluate(values)
	if err != nil {
		return 0, err
	}
	return e.apply(left, right), nil
}

func (e logicalExpression) evaluate(values operands) (float64, error) {
	left, err := e.left.evaluate(values)
	if err != nil {
		return 0, err
	}
	if holds(left) == e.decidedBy {
		return truth(e.decidedBy), nil
	}
	right, err := e.right.evaluate(values)
	if err != nil {
		return 0, err
	}
	return truth(holds(right)), nil
}

func (e callExpression) evaluate(values operands) (float64, error) {
	arguments := make([]float64, len(e.arguments))
	for i, argument := range e.arguments {
		value, err := argument.evaluate(values)
		if err != nil {
			return 0, err
		}
		arguments[i] = value
	}
	return e.apply(arguments), nil
}

// calibrationNumber reads a calibration value that a blueprint declares and an endpoint may replace.
func calibrationNumber(key string, calibration map[string]interface{}) (float64, error) {
	value, declared := calibration[key]
	if !declared {
		return 0, &blueprint.DecodeError{Token: blueprint.ErrCalibrationNotFound, Detail: fmt.Sprintf(errFmtCalibrationKeyNotFound, key)}
	}
	number, isNumber := numconv.ToFloat64(value)
	if !isNumber {
		return 0, &blueprint.DecodeError{Token: blueprint.ErrExpressionEvalFailed, Detail: fmt.Sprintf(errFmtCalibrationNotNumeric, key)}
	}
	return number, nil
}
