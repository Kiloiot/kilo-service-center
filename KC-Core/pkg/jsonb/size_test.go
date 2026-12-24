package jsonb

import (
	"strings"
	"testing"
)

func TestFits(t *testing.T) {
	const limit = 100
	for document, want := range map[string]bool{
		`{"a":1e3,"b":-4e-7,"c":2.5E+10}`:        true,
		`[1e94]`:                                 true,
		`[1e95]`:                                 false,
		`[1e-95]`:                                false,
		`[1E+95]`:                                false,
		`[1e50,1e50]`:                            false,
		`[1e99999999999999999999999]`:            false,
		`["1e99999"]`:                            true,
		`"` + strings.Repeat("x", limit-2) + `"`: true,
		`"` + strings.Repeat("x", limit-1) + `"`: false,
		`{"a":`:                                  true,
		strings.Repeat("[", limit+1):             false,
	} {
		if got := Fits([]byte(document), limit); got != want {
			t.Errorf("Fits(%s) = %t, want %t", document, got, want)
		}
	}
}
