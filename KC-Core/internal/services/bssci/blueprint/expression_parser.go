package blueprint

import "fmt"

// Limits that keep an expression from a blueprint within a small, fixed stack.
const (
	maxExpressionLength = 4096
	maxExpressionDepth  = 64
)

const (
	namePayloadSize  = "size"
	nameLegacyValue  = "value"
	prefixBindsFirst = bindProduct + 1
)

// expressionScope names what an expression may refer to.
type expressionScope struct {
	// components maps every component that may be used to whether it is numeric or boolean.
	components map[string]bool
	current    bool
	payload    bool
}

type expressionParser struct {
	tokens []token
	next   int
	depth  int
	scope  expressionScope
}

// parseExpression reads the whole text as one expression or fails.
func parseExpression(text string, scope expressionScope) (expression, error) {
	if len(text) > maxExpressionLength {
		return nil, fmt.Errorf(errFmtExpressionTooLong, maxExpressionLength)
	}
	tokens, err := tokenizeExpression(text)
	if err != nil {
		return nil, err
	}
	parser := expressionParser{tokens: tokens, scope: scope}
	parsed, err := parser.infix(bindLogicalOr)
	if err != nil {
		return nil, err
	}
	if rest := parser.peek(); rest.kind != tokenEnd {
		return nil, unexpectedToken(rest)
	}
	return parsed, nil
}

func (p *expressionParser) peek() token {
	return p.tokens[p.next]
}

func (p *expressionParser) take() token {
	taken := p.tokens[p.next]
	if taken.kind != tokenEnd {
		p.next++
	}
	return taken
}

func (p *expressionParser) takeSymbol(symbol string) bool {
	if next := p.peek(); next.kind != tokenSymbol || next.text != symbol {
		return false
	}
	p.next++
	return true
}

// infix parses operators that bind at least as strongly as minBinding; equal ones group to the left.
func (p *expressionParser) infix(minBinding int) (expression, error) {
	p.depth++
	defer func() { p.depth-- }()
	if p.depth > maxExpressionDepth {
		return nil, errExpressionTooDeep
	}
	left, err := p.prefix()
	if err != nil {
		return nil, err
	}
	for {
		operator := p.peek()
		binding, isOperator := bindingOf(operator)
		if !isOperator || binding < minBinding {
			return left, nil
		}
		p.next++
		right, err := p.infix(binding + 1)
		if err != nil {
			return nil, err
		}
		left = joinExpressions(operator.text, left, right)
	}
}

func bindingOf(candidate token) (int, bool) {
	if candidate.kind != tokenSymbol {
		return 0, false
	}
	if binding, logical := logicalBindings[candidate.text]; logical {
		return binding, true
	}
	operator, known := infixOperators[candidate.text]
	return operator.binding, known
}

func joinExpressions(symbol string, left, right expression) expression {
	if _, logical := logicalBindings[symbol]; logical {
		return logicalExpression{decidedBy: symbol == symbolOr, left: left, right: right}
	}
	return infixExpression{apply: infixOperators[symbol].apply, left: left, right: right}
}

func (p *expressionParser) prefix() (expression, error) {
	if next := p.peek(); next.kind == tokenSymbol {
		if apply, isPrefix := prefixOperators[next.text]; isPrefix {
			p.next++
			operand, err := p.infix(prefixBindsFirst)
			if err != nil {
				return nil, err
			}
			return callExpression{
				apply:     func(arguments []float64) float64 { return apply(arguments[0]) },
				arguments: []expression{operand},
			}, nil
		}
	}
	return p.operand()
}

func (p *expressionParser) operand() (expression, error) {
	taken := p.take()
	switch taken.kind {
	case tokenNumber:
		return constantExpression(taken.number), nil
	case tokenCurrent:
		return p.currentValue(taken)
	case tokenComponent:
		return p.component(taken)
	case tokenCalibration:
		return calibrationExpression(taken.text), nil
	case tokenName:
		return p.named(taken)
	case tokenSymbol:
		if taken.text == symbolOpen {
			return p.group()
		}
	case tokenEnd:
		return nil, errUnexpectedEndOfExpression
	}
	return nil, unexpectedToken(taken)
}

func (p *expressionParser) group() (expression, error) {
	inner, err := p.infix(bindLogicalOr)
	if err != nil {
		return nil, err
	}
	if !p.takeSymbol(symbolClose) {
		return nil, errMissingClosingParen
	}
	return inner, nil
}

func (p *expressionParser) currentValue(taken token) (expression, error) {
	if !p.scope.current {
		return nil, unexpectedToken(taken)
	}
	return currentExpression{}, nil
}

func (p *expressionParser) component(taken token) (expression, error) {
	numeric, known := p.scope.components[taken.text]
	switch {
	case known && numeric:
		return componentExpression(taken.text), nil
	case known:
		return nil, fmt.Errorf(errFmtComponentNotNumeric, taken.text)
	case taken.text == nameLegacyValue && p.scope.current:
		return currentExpression{}, nil
	default:
		return nil, fmt.Errorf(errFmtComponentUnknown, taken.text)
	}
}

func (p *expressionParser) named(taken token) (expression, error) {
	if p.takeSymbol(symbolOpen) {
		return p.call(taken.text)
	}
	if taken.text == namePayloadSize && p.scope.payload {
		return payloadSizeExpression{}, nil
	}
	if value, known := expressionConstants[taken.text]; known {
		return constantExpression(value), nil
	}
	return nil, unexpectedToken(taken)
}

func (p *expressionParser) call(name string) (expression, error) {
	function, known := mathFunctions[name]
	if !known {
		return nil, fmt.Errorf(errFmtFunctionUnknown, name)
	}
	arguments, err := p.arguments()
	if err != nil {
		return nil, err
	}
	if len(arguments) != function.arguments {
		return nil, fmt.Errorf(errFmtFunctionArguments, name, function.arguments, len(arguments))
	}
	return callExpression{apply: function.apply, arguments: arguments}, nil
}

func (p *expressionParser) arguments() ([]expression, error) {
	var arguments []expression
	for {
		argument, err := p.infix(bindLogicalOr)
		if err != nil {
			return nil, err
		}
		arguments = append(arguments, argument)
		if p.takeSymbol(symbolComma) {
			continue
		}
		if p.takeSymbol(symbolClose) {
			return arguments, nil
		}
		return nil, errMissingClosingParen
	}
}

func unexpectedToken(found token) error {
	if found.kind == tokenEnd {
		return errUnexpectedEndOfExpression
	}
	return fmt.Errorf(errFmtAtPosition, errUnexpectedToken, found.pos)
}
