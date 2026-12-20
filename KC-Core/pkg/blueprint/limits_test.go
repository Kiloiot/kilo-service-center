package blueprint

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

func sizedSpec(size int) string {
	const open, end = `{"version":"1.0","typeEui":"70ABC5C1F000A123","uplink":[{"id":0,"name":"`, `","payload":[{"name":"a","size":8,"type":"uint"}]}]}`
	return open + strings.Repeat("x", size-len(open)-len(end)) + end
}

func TestSpecSizeLimits(t *testing.T) {
	if _, err := TypeEUIFromSpec([]byte(sizedSpec(MaxSpecBytes))); err != nil {
		t.Fatalf("the largest blueprint cannot be saved: %v", err)
	}
	if _, err := TypeEUIFromSpec([]byte(sizedSpec(MaxSpecBytes + 1))); !errors.Is(err, ErrSpecTooLarge) {
		t.Fatalf("error = %v, want %v", err, ErrSpecTooLarge)
	}
	if _, err := ParseAndValidate([]byte(sizedSpec(maxReadSpecBytes))); err != nil {
		t.Fatalf("a stored blueprint the database made longer cannot be read: %v", err)
	}
	var parse *ParseError
	if _, err := ParseAndValidate([]byte(sizedSpec(maxReadSpecBytes + 1))); !errors.As(err, &parse) || parse.Token != ErrBlueprintTooLarge {
		t.Fatalf("error = %v, want %s", err, ErrBlueprintTooLarge)
	}
}

// Every component that refers to a shared definition calculates its function again.
func TestCheckLayout_CountsASharedFunctionForEveryUse(t *testing.T) {
	const functionLength = 4096
	for uses, token := range map[int]string{
		maxFormatExpressionBytes / functionLength:   "",
		maxFormatExpressionBytes/functionLength + 1: ErrExpressionsTooLong,
	} {
		components := make([]string, uses)
		for i := range components {
			components[i] = fmt.Sprintf(`{"name":"c%d","component":"shared"}`, i)
		}
		spec, err := ParseAndValidate([]byte(`{"version":"1.0","typeEui":"70ABC5C1F000A123",
			"component":{"shared":{"size":8,"type":"uint","func":"` + strings.Repeat("$", functionLength) + `"}},
			"uplink":[{"id":0,"payload":[` + strings.Join(components, ",") + `]}]}`))
		if err != nil {
			t.Fatalf("ParseAndValidate: %v", err)
		}
		err = spec.Uplink[0].CheckLayout()
		var invalid *ValidationError
		if token == "" && err != nil || token != "" && (!errors.As(err, &invalid) || invalid.Token != token) {
			t.Fatalf("%d uses: error = %v, want %q", uses, err, token)
		}
	}
}

// The database writes numbers out: 1e100000 comes back as 100,001 characters.
func TestCheckSpecSize_CountsNumbersWrittenOut(t *testing.T) {
	const spec = `{"version":"1.0","typeEui":"70ABC5C1F000A123","x":[%s]}`
	for numbers, tooLarge := range map[string]bool{
		"1e3,2.5E+10,-4e-7,0.1":             false,
		"1e60000":                           false,
		"1e60000,1e60000":                   true,
		"1e100000":                          true,
		"1E+100000":                         true,
		"-1e-100000":                        true,
		"1e99999999999999999999":            true,
		"1e-99999999999999999999":           true,
		`"1e100000"`:                        false,
		strings.Repeat("1e300,", 300) + "1": true,
	} {
		if _, err := TypeEUIFromSpec([]byte(fmt.Sprintf(spec, numbers))); errors.Is(err, ErrSpecTooLarge) != tooLarge || !tooLarge && err != nil {
			t.Errorf("%.40s: error = %v, too large = %v", numbers, err, tooLarge)
		}
	}
	if err := CheckSpecSize([]byte(`{"a":`)); err != nil {
		t.Errorf("malformed JSON is reported as too large: %v", err)
	}
}
