package blueprint

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"reflect"
	"strings"
	"testing"

	pkgblueprint "github.com/Kiloiot/kilo-service-center/KC-Core/pkg/blueprint"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/testutil"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

const floatTolerance = 1e-9

// uplinkSpec wraps one format object body (without its id) into a blueprint.
func uplinkSpec(formatBody string) string {
	return `{"version":"1.0","typeEui":"70ABC5C1F000A123","calibration":{"offset":2,"label":"x"},
		"component":{"shared":{"size":8,"type":"uint","func":"$*2"}},
		"uplink":[{"id":0,` + formatBody + `}]}`
}

func decodeHex(t *testing.T, spec, payload string, format uint8, calibration map[string]interface{}) *pkgblueprint.DecodeResult {
	t.Helper()
	raw, err := hex.DecodeString(payload)
	if err != nil {
		t.Fatalf("payload: %v", err)
	}
	res, err := newTestDecoder(t, &recordedKeys{}, &memoryCounters{}).Decode(testutil.TestContext(),
		&models.Blueprint{SpecJSON: json.RawMessage(spec)}, raw, format, calibration, nil)
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	return res
}

// asJSON is the form every consumer receives.
func asJSON(t *testing.T, value interface{}) map[string]interface{} {
	t.Helper()
	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	decoded := map[string]interface{}{}
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	return decoded
}

func assertDecoded(t *testing.T, res *pkgblueprint.DecodeResult, want string) {
	t.Helper()
	if !res.Success {
		t.Fatalf("decode failed: %s %s", res.ErrorCode, res.ErrorDetail)
	}
	expected := map[string]interface{}{}
	if err := json.Unmarshal([]byte(want), &expected); err != nil {
		t.Fatalf("want: %v", err)
	}
	got := asJSON(t, res.DecodedData)
	if len(got) != len(expected) {
		t.Fatalf("fields = %v, want %v", got, expected)
	}
	for name, wantValue := range expected {
		gotNumber, gotIsNumber := got[name].(float64)
		wantNumber, wantIsNumber := wantValue.(float64)
		if gotIsNumber && wantIsNumber && math.Abs(gotNumber-wantNumber) < floatTolerance {
			continue
		}
		if !reflect.DeepEqual(got[name], wantValue) {
			t.Fatalf("%s = %v, want %v (all: %v)", name, got[name], wantValue, got)
		}
	}
}

type specCase struct {
	name    string
	format  string
	payload string
	want    string
}

func runSpecCases(t *testing.T, cases []specCase) {
	t.Helper()
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			assertDecoded(t, decodeHex(t, uplinkSpec(tt.format), tt.payload, 0, nil), tt.want)
		})
	}
}

func TestAL_6_1_OfficialExample(t *testing.T) {
	spec := `{"version":"1.0","typeEui":"70ABC5C1F000A123",
		"meta":{"vendor":"BehrTech","name":"Smart Sensor","hardwareVersion":"1.1","firmwareVersion":"2.0"},
		"uplink":[{"id":0,"payload":[
			{"name":"AccelerationX","component":"acceleration"},{"name":"AccelerationY","component":"acceleration"},
			{"name":"AccelerationZ","component":"acceleration"},{"name":"Pressure","component":"pressure"},
			{"name":"Humidity","component":"humidity"},{"name":"Temperature","component":"temperature"},
			{"name":"Latitude","component":"latlong"},{"name":"Longitude","component":"latlong"},
			{"name":"Battery","component":"battery"}]}],
		"component":{
			"acceleration":{"size":16,"type":"int","func":"$/1000","unit":"g"},
			"pressure":{"size":16,"type":"uint","func":"$/10+$calibration.pressOffset","unit":"hPa"},
			"humidity":{"size":8,"type":"uint","func":"","unit":"%"},
			"temperature":{"size":16,"type":"int","func":"$/10+$calibration.tempOffset","unit":"°C"},
			"latlong":{"size":32,"type":"int","func":"$/10000000","unit":"°"},
			"battery":{"size":16,"type":"uint","func":"$/1000","unit":"V"}},
		"calibration":{"tempOffset":0.1,"pressOffset":1.2}}`
	res := decodeHex(t, spec, "00f3fff003e727862e012e1a064f6e0011cd4a1022", 0, nil)
	assertDecoded(t, res, `{"AccelerationX":0.243,"AccelerationY":-0.016,"AccelerationZ":0.999,"Pressure":1013.0,
		"Humidity":46,"Temperature":30.3,"Latitude":43.6621166,"Longitude":0.1166666,"Battery":4.13}`)
}

func TestAL_2_2_7_PayloadLayout(t *testing.T) {
	runSpecCases(t, []specCase{
		{"hidden component is left out and stays usable",
			`"payload":[{"name":"raw","size":8,"type":"uint","hidden":true},{"name":"t","size":8,"type":"uint","func":"$+$raw"}]`,
			"0203", `{"t":5}`},
		{"string takes the rest", `"payload":[{"name":"id","size":8,"type":"uint"},{"name":"s","size":-1,"type":"string"}]`,
			"01414243", `{"id":1,"s":"ABC"}`},
		{"binary takes the rest", `"payload":[{"name":"b","size":-1,"type":"binary"}]`, "0aff", `{"b":"Cv8="}`},
		{"the rest can be empty", `"payload":[{"name":"id","size":8,"type":"uint"},{"name":"s","size":-1,"type":"string"}]`,
			"01", `{"id":1,"s":""}`},
		{"component reference", `"payload":[{"name":"a","component":"shared"}]`, "05", `{"a":10}`},
	})
}

func TestAL_2_2_8_VirtualValues(t *testing.T) {
	runSpecCases(t, []specCase{
		{"product of two components",
			`"payload":[{"name":"voltage","size":8,"type":"uint"},{"name":"current","size":8,"type":"uint"}],
			 "virtual":[{"name":"power","func":"$voltage*$current","unit":"W"}]`,
			"0b0a", `{"voltage":11,"current":10,"power":110}`},
		{"uses input values",
			`"payload":[{"name":"a","size":8,"type":"uint","func":"$/10"}],"virtual":[{"name":"v","func":"$a+1"}]`,
			"0a", `{"a":1,"v":11}`},
		{"condition not met",
			`"payload":[{"name":"a","size":8,"type":"uint"}],"virtual":[{"name":"v","func":"$a","condition":"$a > 5"}]`,
			"05", `{"a":5}`},
	})
}

func TestAL_2_2_9_2_DataTypes(t *testing.T) {
	one := func(fieldType string, size string) string {
		return `"payload":[{"name":"v","size":` + size + `,"type":"` + fieldType + `"}]`
	}
	runSpecCases(t, []specCase{
		{"float 16", one("float", "16"), "3c00", `{"v":1}`},
		{"float 16 subnormal", one("float", "16"), "0001", `{"v":0.000000059604644775390625}`},
		{"float 16 negative", one("float", "16"), "c000", `{"v":-2}`},
		{"float 32 below one", one("float", "32"), "3f000000", `{"v":0.5}`},
		{"float 32 negative below one", one("float", "32"), "be800000", `{"v":-0.25}`},
		{"float 32", one("float", "32"), "41ac0000", `{"v":21.5}`},
		{"float 64 below one", one("float", "64"), "3fb999999999999a", `{"v":0.1}`},
		{"float without a number is left out", one("float", "32"), "7fc00000", `{}`},
		{"int 64", one("int", "64"), "ffffffffffffffff", `{"v":-1}`},
		{"int 1 bit padding", `"payload":[{"name":"v","size":12,"type":"int"},{"name":"p","size":4,"type":"uint"}]`,
			"fff0", `{"v":-1,"p":0}`},
		{"bool 8 bit", one("bool", "8"), "01", `{"v":true}`},
		{"bool 8 bit zero", one("bool", "8"), "00", `{"v":false}`},
		{"two 4-bit binaries",
			`"payload":[{"name":"a","size":4,"type":"binary"},{"name":"b","size":4,"type":"binary"}]`,
			"ab", `{"a":"Cg==","b":"Cw=="}`},
		{"string off a byte boundary",
			`"payload":[{"name":"n","size":4,"type":"uint"},{"name":"s","size":8,"type":"string"},{"name":"p","size":4,"type":"uint"}]`,
			"1410", `{"n":1,"s":"A","p":0}`},
		{"zero bytes in a string", one("string", "40"), "4100420000", `{"v":"A\u0000B"}`},
	})
	res := decodeHex(t, uplinkSpec(one("uint", "64")), "fffffffffffffffe", 0, nil)
	if res.DecodedData["v"] != uint64(math.MaxUint64-1) {
		t.Fatalf("uint 64 = %v, want it exact", res.DecodedData["v"])
	}
}

func TestAL_2_2_10_Endianness(t *testing.T) {
	split := `"payload":[{"name":"a","size":4,"type":"uint"},{"name":"b","size":12,"type":"uint"}]`
	runSpecCases(t, []specCase{
		{"big endian", split, "abcd", `{"a":10,"b":3021}`},
		{"little endian", `"littleEndian":true,` + split, "abcd", `{"a":11,"b":3290}`},
		{"little endian signed off a byte boundary",
			`"littleEndian":true,"payload":[{"name":"p","size":4,"type":"uint"},{"name":"v","size":12,"type":"int"}]`,
			"1eff", `{"p":14,"v":-15}`},
		{"little endian bytes", `"littleEndian":true,"payload":[{"name":"v","size":16,"type":"int"}]`, "feff", `{"v":-2}`},
		{"little endian float", `"littleEndian":true,"payload":[{"name":"v","size":32,"type":"float"}]`, "0000003f", `{"v":0.5}`},
		{"little endian keeps the string order", `"littleEndian":true,"payload":[{"name":"v","size":16,"type":"string"}]`,
			"4142", `{"v":"AB"}`},
		{"little endian partial binary",
			`"littleEndian":true,"payload":[{"name":"a","size":4,"type":"binary"},{"name":"b","size":12,"type":"binary"}]`,
			"abcd", `{"a":"Cw==","b":"2gw="}`},
	})
}

func TestAL_2_2_11_Functions(t *testing.T) {
	runSpecCases(t, []specCase{
		{"other component before its function",
			`"payload":[{"name":"a","size":8,"type":"uint","func":"$/10"},{"name":"b","size":8,"type":"uint","func":"$+$a"}]`,
			"6402", `{"a":10,"b":102}`},
		{"later component",
			`"payload":[{"name":"a","size":8,"type":"uint","func":"$*$exponent"},{"name":"exponent","size":8,"type":"uint"}]`,
			"0503", `{"a":15,"exponent":3}`},
		{"boolean operand",
			`"payload":[{"name":"on","size":8,"type":"bool"},{"name":"b","size":8,"type":"uint","func":"$*$on"}]`,
			"0705", `{"on":true,"b":5}`},
		{"rounding example", `"payload":[{"name":"k","size":16,"type":"uint","func":"round($ - 273.15)"}]`, "0129", `{"k":24}`},
		{"a component named value",
			`"payload":[{"name":"value","size":8,"type":"uint"},{"name":"b","size":8,"type":"uint","func":"$value+$"}]`,
			"0102", `{"value":1,"b":3}`},
		{"division by zero has no value",
			`"payload":[{"name":"a","size":8,"type":"uint"},{"name":"b","size":8,"type":"uint","func":"$/$a"}]`, "0005", `{"a":0}`},
		{"infinite result has no value",
			`"payload":[{"name":"a","size":8,"type":"uint"},{"name":"b","size":8,"type":"uint","func":"exp(1000)*$"}]`, "0005", `{"a":0}`},
		{"absent operand has no value",
			`"payload":[{"name":"a","size":8,"type":"uint"},{"name":"b","size":8,"type":"uint","condition":"$a==1"}],
			 "virtual":[{"name":"v","func":"$b*2"}]`, "00", `{"a":0}`},
	})
}

func TestAL_2_2_12_Conditions(t *testing.T) {
	valve := `"payload":[{"name":"valve","size":8,"type":"uint"},{"name":"pressure","condition":"$valve == 0x01","size":16,"type":"uint"}]`
	runSpecCases(t, []specCase{
		{"met", valve, "012786", `{"valve":1,"pressure":10118}`},
		{"not met consumes nothing", valve, "00", `{"valve":0}`},
		{"input value of a component with a function",
			`"payload":[{"name":"f","size":8,"type":"uint","func":"$*10"},{"name":"x","size":8,"type":"uint","condition":"$f==1"}]`,
			"0107", `{"f":10,"x":7}`},
		{"payload size", `"payload":[{"name":"a","size":8,"type":"uint"},{"name":"x","size":8,"type":"uint","condition":"size > 1"}]`,
			"0107", `{"a":1,"x":7}`},
		{"absent operand is not met",
			`"payload":[{"name":"a","size":8,"type":"uint"},{"name":"b","size":8,"type":"uint","condition":"$a==1"},
			            {"name":"c","size":8,"type":"uint","condition":"$b!=1"}]`, "00", `{"a":0}`},
		{"division by zero is not met",
			`"payload":[{"name":"a","size":8,"type":"uint"},{"name":"b","size":8,"type":"uint","condition":"1/$a"}]`, "00", `{"a":0}`},
		{"boolean literal", `"payload":[{"name":"a","size":8,"type":"bool"},{"name":"x","size":8,"type":"uint","condition":"$a == true"}]`,
			"0107", `{"a":true,"x":7}`},
	})
}

func TestAL_2_2_13_Calibration(t *testing.T) {
	spec := uplinkSpec(`"payload":[{"name":"a","size":8,"type":"uint","func":"$+$calibration.offset"}]`)
	assertDecoded(t, decodeHex(t, spec, "01", 0, nil), `{"a":3}`)
	assertDecoded(t, decodeHex(t, spec, "01", 0, map[string]interface{}{"offset": 5.0}), `{"a":6}`)
}

func TestAL_2_2_14_And_15_Expressions(t *testing.T) {
	tests := map[string]float64{
		"1 + pow(2, 3) * 4": 33, "1e2": 100, "1.5E-1": 0.15, ".5": 0.5, "5.": 5, "$+0x10": 17, "0X1f": 31, "010": 8, "0": 0, "09.5": 9.5,
		"pi": math.Pi, "e": math.E, "5 % 2": 1, "-7 % 3": -1, "7&3": 3, "1|6": 7, "5^1": 4, "~0": -1, "1<<4": 16, "256>>4": 16,
		"1.6 & 3": 2, "!0": 1, "!5": 0, "0.4 && 1": 0, "2 && 3": 1, "0 || 0": 0, "1 || 0 && 0": 1, "1 + 2 == 3": 1, "1 < 2 == 1": 1,
		"1 | 2 ^ 2 & 3": 1, "1 << 2 + 1": 8, "3 > 2 > 1": 0, "2 >= 2": 1, "2 <= 1": 0, "1 != 2": 1, "-(2+3)": -5, "- -2": 2, "+3": 3,
		"10 - 3 - 2": 5, "100 / 10 / 2": 5, "(1+2)*3": 9, "abs(-2)": 2, "acos(1)": 0, "asin(0)": 0, "atan(0)": 0, "atan2(0, 1)": 0,
		"ceil(1.2)": 2, "cos(0)": 1, "cosh(0)": 1, "exp(0)": 1, "floor(1.8)": 1, "ln(e)": 1, "log(e)": 1, "max(1, 3)": 3, "min(1, 3)": 1,
		"pow(2, 10)": 1024, "round(2.5)": 3, "round(-2.5)": -3, "sin(0)": 0, "sinh(0)": 0, "sqrt(9)": 3, "tan(0)": 0, "tanh(0)": 0,
	}
	for expression, want := range tests {
		t.Run(expression, func(t *testing.T) {
			format := `"payload":[{"name":"a","size":8,"type":"uint","func":"` + expression + `"}]`
			encoded, err := json.Marshal(map[string]float64{"a": want})
			if err != nil {
				t.Fatal(err)
			}
			assertDecoded(t, decodeHex(t, uplinkSpec(format), "01", 0, nil), string(encoded))
		})
	}
}

func TestDecode_Refusals(t *testing.T) {
	withFunc := func(expression string) string {
		return `"payload":[{"name":"a","size":8,"type":"uint","func":"` + expression + `"}]`
	}
	withCondition := func(expression string) string {
		return `"payload":[{"name":"a","size":8,"type":"uint"},{"name":"s","size":8,"type":"string"},
			{"name":"b","size":8,"type":"uint","condition":"` + expression + `"},{"name":"late","size":8,"type":"uint"}]`
	}
	field := func(attributes string) string { return `"payload":[{"name":"a",` + attributes + `}]` }
	tests := []struct {
		name, format, payload, token string
	}{
		{"payload longer than declared", field(`"size":8,"type":"uint"`), "0102", pkgblueprint.ErrPayloadSizeMismatch},
		{"unused bits", field(`"size":4,"type":"uint"`), "01", pkgblueprint.ErrPayloadSizeMismatch},
		{"payload shorter than declared", field(`"size":16,"type":"uint"`), "01", pkgblueprint.ErrPayloadTooShort},
		{"text after the expression", withFunc("1 abc"), "01", pkgblueprint.ErrInvalidExpression},
		{"joined number", withFunc("1abc"), "01", pkgblueprint.ErrInvalidExpression},
		{"bad octal", withFunc("08"), "01", pkgblueprint.ErrInvalidExpression},
		{"two decimal points", withFunc("1.2.3"), "01", pkgblueprint.ErrInvalidExpression},
		{"exponent without digits", withFunc("1e"), "01", pkgblueprint.ErrInvalidExpression},
		{"unknown component", withFunc("$+$nope"), "01", pkgblueprint.ErrInvalidExpression},
		{"unknown function", withFunc("cbrt(8)"), "01", pkgblueprint.ErrInvalidExpression},
		{"missing argument", withFunc("pow(2)"), "01", pkgblueprint.ErrInvalidExpression},
		{"unclosed parenthesis", withFunc("(1+2"), "01", pkgblueprint.ErrInvalidExpression},
		{"missing operand", withFunc("1+"), "01", pkgblueprint.ErrInvalidExpression},
		{"payload size in a function", withFunc("size"), "01", pkgblueprint.ErrInvalidExpression},
		{"deep nesting", withFunc(strings.Repeat("(", 5000)), "01", pkgblueprint.ErrInvalidExpression},
		{"deep negation", withFunc(strings.Repeat("-", 3000) + "1"), "01", pkgblueprint.ErrInvalidExpression},
		{"unknown calibration", withFunc("$*$calibration.nope"), "01", pkgblueprint.ErrCalibrationNotFound},
		{"calibration that is no number", withFunc("$*$calibration.label"), "01", pkgblueprint.ErrExpressionEvalFailed},
		{"unknown calibration in a condition", withCondition("$calibration.nope"), "01410203", pkgblueprint.ErrCalibrationNotFound},
		{"own value in a condition", withCondition("$ == 1"), "01410203", pkgblueprint.ErrInvalidExpression},
		{"later component in a condition", withCondition("$late == 1"), "01410203", pkgblueprint.ErrInvalidExpression},
		{"text component in a condition", withCondition("$s == 1"), "01410203", pkgblueprint.ErrInvalidExpression},
		{"virtual value used by another", `"payload":[{"name":"a","size":8,"type":"uint"}],
			"virtual":[{"name":"v","func":"$a"},{"name":"w","func":"$v"}]`, "01", pkgblueprint.ErrInvalidExpression},
		{"function on text", field(`"size":8,"type":"string","func":"$+1"`), "41", pkgblueprint.ErrInvalidExpression},
		{"unknown type", field(`"size":8,"type":"bitmap"`), "01", pkgblueprint.ErrInvalidFieldType},
		{"integer over 64 bit", field(`"size":72,"type":"uint"`), "010203040506070809", pkgblueprint.ErrInvalidBitSize},
		{"float 24", field(`"size":24,"type":"float"`), "010203", pkgblueprint.ErrInvalidBitSize},
		{"string of 12 bit", field(`"size":12,"type":"string"`), "0102", pkgblueprint.ErrInvalidBitSize},
		{"no size", field(`"type":"uint"`), "01", pkgblueprint.ErrInvalidBitSize},
		{"negative size", field(`"size":-2,"type":"string"`), "01", pkgblueprint.ErrInvalidBitSize},
		{"open size on a number", field(`"size":-1,"type":"uint"`), "01", pkgblueprint.ErrInvalidBitSize},
		{"open size before the end", `"payload":[{"name":"a","size":-1,"type":"string"},{"name":"b","size":8,"type":"uint"}]`,
			"4101", pkgblueprint.ErrInvalidBitSize},
		{"name used twice", `"payload":[{"name":"a","size":8,"type":"uint"},{"name":"a","size":8,"type":"uint"}]`,
			"0102", pkgblueprint.ErrDuplicateComponentName},
		{"virtual name used twice", `"payload":[{"name":"a","size":8,"type":"uint"}],"virtual":[{"name":"a","func":"1"}]`,
			"01", pkgblueprint.ErrDuplicateComponentName},
		{"huge offset", field(`"size":8,"type":"uint","offset":9223372036854775807`), "01", pkgblueprint.ErrPayloadTooShort},
		{"negative offset", field(`"size":8,"type":"uint","offset":-8`), "01", pkgblueprint.ErrInvalidBitOffset},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := decodeHex(t, uplinkSpec(tt.format), tt.payload, 0, nil)
			if res.Success || res.ErrorCode != tt.token || res.DecodedData != nil {
				t.Fatalf("result = %+v, want %s and no fields", res, tt.token)
			}
		})
	}
}

func TestAL_3_CryptoModeNotation(t *testing.T) {
	tests := []struct {
		crypto, token string
	}{
		{"1", pkgblueprint.ErrApplicationKeyMissing}, {"17", pkgblueprint.ErrApplicationKeyMissing},
		{"33", pkgblueprint.ErrApplicationKeyMissing}, {"49", pkgblueprint.ErrApplicationKeyMissing},
		{"65", pkgblueprint.ErrApplicationKeyMissing}, {"81", pkgblueprint.ErrApplicationKeyMissing},
		{`"0x11"`, pkgblueprint.ErrApplicationKeyMissing}, {`"65"`, pkgblueprint.ErrApplicationKeyMissing},
		{"2", pkgblueprint.ErrInvalidCryptoMode}, {"-1", pkgblueprint.ErrInvalidCryptoMode}, {`"aes"`, pkgblueprint.ErrInvalidCryptoMode},
		{`"1_7"`, pkgblueprint.ErrInvalidCryptoMode}, {`"0b10001"`, pkgblueprint.ErrInvalidCryptoMode}, {`"0x"`, pkgblueprint.ErrInvalidCryptoMode},
	}
	for _, tt := range tests {
		t.Run(tt.crypto, func(t *testing.T) {
			format := `"crypto":` + tt.crypto + `,"payload":[{"name":"a","size":8,"type":"uint"}]`
			res := decodeHex(t, uplinkSpec(format), "0102030405060708", 0, nil)
			if res.Success || res.ErrorCode != tt.token || res.DecodedData != nil {
				t.Fatalf("result = %+v, want %s and no fields", res, tt.token)
			}
		})
	}
	for _, open := range []string{``, `"crypto":0,`, `"crypto":"0",`, `"crypto":"0x00",`, `"crypto":null,`, `"crypto":"",`} {
		res := decodeHex(t, uplinkSpec(open+`"payload":[{"name":"a","size":8,"type":"uint"}]`), "01", 0, nil)
		assertDecoded(t, res, `{"a":1}`)
	}
}

func TestDecode_UnknownFormatNamesIt(t *testing.T) {
	res := decodeHex(t, uplinkSpec(`"payload":[{"name":"a","size":8,"type":"uint"}]`), "01", 0x83, nil)
	if res.ErrorCode != pkgblueprint.ErrFormatIDNotFound || !strings.Contains(res.ErrorDetail, "M-Bus Adaptation Layer") {
		t.Fatalf("result = %+v", res)
	}
}

// Attributes KiloCenter accepted before the specification had their counterpart keep working.
func TestDecode_LegacyAttributes(t *testing.T) {
	runSpecCases(t, []specCase{
		{"scale and bias", `"payload":[{"name":"a","size":8,"type":"uint","scale":0.5,"bias":1}]`, "04", `{"a":3}`},
		{"scale before the function", `"payload":[{"name":"a","size":8,"type":"uint","scale":0.5,"func":"$+1"}]`, "04", `{"a":3}`},
		{"calibration factor", `"payload":[{"name":"a","size":8,"type":"uint","calibration":"offset"}]`, "04", `{"a":8}`},
		{"enum", `"payload":[{"name":"a","size":8,"type":"enum","enum":{"1":"open"}}]`, "01", `{"a":"open"}`},
		{"bytes", `"payload":[{"name":"a","size":16,"type":"bytes"}]`, "0aff", `{"a":"Cv8="}`},
		{"offsets may skip bits", `"payload":[{"name":"a","size":8,"type":"uint","offset":8}]`, "010203", `{"a":2}`},
		{"$value", `"payload":[{"name":"a","size":8,"type":"uint","func":"$value*2"}]`, "04", `{"a":8}`},
	})
}

func TestAL_2_2_11_SkippedOperandsAreNotRead(t *testing.T) {
	const absent = `"payload":[{"name":"a","size":8,"type":"uint"},{"name":"b","size":8,"type":"uint","condition":"$a > 5"}],"virtual":`
	runSpecCases(t, []specCase{
		{"and skips an absent component", absent + `[{"name":"v","func":"0 && $b"}]`, "01", `{"a":1,"v":0}`},
		{"or skips an absent component", absent + `[{"name":"v","func":"1 || $b"}]`, "01", `{"a":1,"v":1}`},
		{"and skips unknown calibration", absent + `[{"name":"v","func":"0 && $calibration.nope"}]`, "01", `{"a":1,"v":0}`},
		{"or skips unknown calibration", absent + `[{"name":"v","func":"1 || $calibration.nope"}]`, "01", `{"a":1,"v":1}`},
	})
}

func TestAL_2_2_11_LongChain(t *testing.T) {
	chain := strings.Repeat("$+", maxExpressionLength/2-1) + "$"
	res := decodeHex(t, uplinkSpec(`"payload":[{"name":"a","size":8,"type":"uint","func":"`+chain+`"}]`), "01", 0, nil)
	assertDecoded(t, res, `{"a":2048}`)
}

func TestAL_2_2_11_BoolAndEnumInFunctions(t *testing.T) {
	runSpecCases(t, []specCase{
		{"bool", `"payload":[{"name":"on","size":8,"type":"bool"}],"virtual":[{"name":"v","func":"$on*10"}]`, "01", `{"on":true,"v":10}`},
		{"enum", `"payload":[{"name":"e","size":8,"type":"enum"}],"virtual":[{"name":"v","func":"$e+1"}]`, "02", `{"e":2,"v":3}`},
	})
}

func TestDecode_ReadsTheSameBitsOnlySoOften(t *testing.T) {
	for _, tc := range []struct {
		name          string
		payloadBytes  int
		reads         int
		wantErrorCode string
	}{
		{"a status byte read twenty times", 1, 20, ""},
		{"the longest payload read eight times", 245, 8, ""},
		{"the longest payload read nine times", 245, 9, pkgblueprint.ErrPayloadReadLimit},
	} {
		t.Run(tc.name, func(t *testing.T) {
			components := make([]string, tc.reads)
			for i := range components {
				components[i] = fmt.Sprintf(`{"name":"c%d","offset":0,"size":%d,"type":"binary"}`, i, 8*tc.payloadBytes)
			}
			res := decodeHex(t, uplinkSpec(`"payload":[`+strings.Join(components, ",")+`]`), strings.Repeat("01", tc.payloadBytes), 0, nil)
			if res.ErrorCode != tc.wantErrorCode {
				t.Fatalf("error code = %q (%s), want %q", res.ErrorCode, res.ErrorDetail, tc.wantErrorCode)
			}
		})
	}
}

func TestAL_2_2_10_TextThatIsNotUTF8FailsTheDecode(t *testing.T) {
	res := decodeHex(t, uplinkSpec(`"payload":[{"name":"v","size":16,"type":"string"}]`), "ff41", 0, nil)

	if res.Success {
		t.Fatalf("decoded %v, want a failure", res.DecodedData)
	}
	if res.ErrorCode != pkgblueprint.ErrTypeConversionFailed {
		t.Fatalf("error code = %s, want %s", res.ErrorCode, pkgblueprint.ErrTypeConversionFailed)
	}
}
