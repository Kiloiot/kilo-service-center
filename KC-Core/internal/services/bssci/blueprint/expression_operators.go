package blueprint

import "math"

// Binding strengths of the infix operators, in the order of ANSI C (AL 1.1.0 section 2.2.15).
const (
	bindLogicalOr = iota + 1
	bindLogicalAnd
	bindBitOr
	bindBitXor
	bindBitAnd
	bindEquality
	bindRelation
	bindShift
	bindSum
	bindProduct
)

const (
	symbolAnd        = "&&"
	symbolOr         = "||"
	symbolOpen       = "("
	symbolClose      = ")"
	symbolComma      = ","
	shiftWidth       = 64
	signedIntegerEnd = float64(1 << 63)
	integerEnd       = float64(1 << 64)
)

type infixOperator struct {
	binding int
	apply   func(left, right float64) float64
}

// infixOperators holds Table 18 except && and ||, which evaluate their right side only when needed.
var infixOperators = map[string]infixOperator{
	"|":  {bindBitOr, onIntegers(func(a, b int64) int64 { return a | b })},
	"^":  {bindBitXor, onIntegers(func(a, b int64) int64 { return a ^ b })},
	"&":  {bindBitAnd, onIntegers(func(a, b int64) int64 { return a & b })},
	"==": {bindEquality, func(a, b float64) float64 { return truth(a == b) }},
	"!=": {bindEquality, func(a, b float64) float64 { return truth(a != b) }},
	"<":  {bindRelation, func(a, b float64) float64 { return truth(a < b) }},
	">":  {bindRelation, func(a, b float64) float64 { return truth(a > b) }},
	"<=": {bindRelation, func(a, b float64) float64 { return truth(a <= b) }},
	">=": {bindRelation, func(a, b float64) float64 { return truth(a >= b) }},
	"<<": {bindShift, shifted(func(a int64, by uint) int64 { return a << by })},
	">>": {bindShift, shifted(func(a int64, by uint) int64 { return a >> by })},
	"+":  {bindSum, func(a, b float64) float64 { return a + b }},
	"-":  {bindSum, func(a, b float64) float64 { return a - b }},
	"*":  {bindProduct, func(a, b float64) float64 { return a * b }},
	"/":  {bindProduct, func(a, b float64) float64 { return a / b }},
	"%":  {bindProduct, math.Mod},
}

var logicalBindings = map[string]int{symbolOr: bindLogicalOr, symbolAnd: bindLogicalAnd}

var prefixOperators = map[string]func(float64) float64{
	"+": func(a float64) float64 { return a },
	"-": func(a float64) float64 { return -a },
	"!": func(a float64) float64 { return truth(!holds(a)) },
	"~": func(a float64) float64 {
		return onIntegers(func(value, _ int64) int64 { return ^value })(a, 0)
	},
}

const (
	unaryArguments  = 1
	binaryArguments = 2
)

type mathFunction struct {
	arguments int
	apply     func(arguments []float64) float64
}

var mathFunctions = map[string]mathFunction{
	"abs": unary(math.Abs), "acos": unary(math.Acos), "asin": unary(math.Asin), "atan": unary(math.Atan),
	"ceil": unary(math.Ceil), "cos": unary(math.Cos), "cosh": unary(math.Cosh), "exp": unary(math.Exp),
	"floor": unary(math.Floor), "ln": unary(math.Log), "log": unary(math.Log), "round": unary(math.Round),
	"sin": unary(math.Sin), "sinh": unary(math.Sinh), "sqrt": unary(math.Sqrt), "tan": unary(math.Tan), "tanh": unary(math.Tanh),
	"atan2": binary(math.Atan2), "pow": binary(math.Pow), "max": binary(math.Max), "min": binary(math.Min),
}

// expressionConstants holds Table 17 and the boolean names older blueprints compare with.
var expressionConstants = map[string]float64{"pi": math.Pi, "e": math.E, "true": 1, "false": 0}

func unary(apply func(float64) float64) mathFunction {
	return mathFunction{unaryArguments, func(arguments []float64) float64 { return apply(arguments[0]) }}
}

func binary(apply func(a, b float64) float64) mathFunction {
	return mathFunction{binaryArguments, func(arguments []float64) float64 { return apply(arguments[0], arguments[1]) }}
}

func truth(condition bool) float64 {
	if condition {
		return 1
	}
	return 0
}

// holds reads a logical operand: it is rounded to the nearest integer first.
func holds(value float64) bool {
	return math.Round(value) != 0
}

// onIntegers rounds both operands to the nearest integer, as bitwise operators require.
func onIntegers(apply func(a, b int64) int64) func(a, b float64) float64 {
	return func(a, b float64) float64 {
		left, leftFits := toInteger(a)
		right, rightFits := toInteger(b)
		if !leftFits || !rightFits {
			return math.NaN()
		}
		return float64(apply(left, right))
	}
}

func shifted(apply func(a int64, by uint) int64) func(a, b float64) float64 {
	return func(a, b float64) float64 {
		value, fits := toInteger(a)
		by := math.Round(b)
		if !fits || math.IsNaN(by) || by < 0 || by >= shiftWidth {
			return math.NaN()
		}
		return float64(apply(value, uint(by)))
	}
}

// toInteger rounds to the nearest 64-bit integer; unsigned values keep their bit pattern.
func toInteger(value float64) (int64, bool) {
	rounded := math.Round(value)
	switch {
	case math.IsNaN(rounded) || rounded < -signedIntegerEnd || rounded >= integerEnd:
		return 0, false
	case rounded >= signedIntegerEnd:
		return int64(uint64(rounded)), true //nolint:gosec // G115: the bit pattern is kept on purpose
	default:
		return int64(rounded), true
	}
}
