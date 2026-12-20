package blueprint

import (
	"errors"
	"testing"
)

func TestCheckDefinition(t *testing.T) {
	const valid = `{"name":"a","size":8,"type":"uint"}`
	tests := []struct {
		name, body, token string
	}{
		{"valid", `"uplink":[{"id":0,"crypto":17,"payload":[` + valid + `],"virtual":[{"name":"v","func":"$a"}]}]`, ""},
		{"valid downlink only", `"downlink":[{"id":0,"payload":[` + valid + `]}]`, ""},
		{"no format id", `"uplink":[{"payload":[` + valid + `]}]`, ErrMissingFormatID},
		{"unknown crypto mode", `"uplink":[{"id":0,"crypto":2,"payload":[` + valid + `]}]`, ErrInvalidCryptoMode},
		{"empty crypto mode", `"uplink":[{"id":0,"crypto":"","payload":[` + valid + `]}]`, ""},
		{"null crypto mode", `"uplink":[{"id":0,"crypto":null,"payload":[` + valid + `]}]`, ""},
		{"component name", `"uplink":[{"id":0,"payload":[{"name":"1a","size":8,"type":"uint"}]}]`, ErrInvalidComponentName},
		{"virtual name", `"uplink":[{"id":0,"payload":[` + valid + `],"virtual":[{"name":"v-1","func":"$a"}]}]`, ErrInvalidComponentName},
		{"name used twice", `"uplink":[{"id":0,"payload":[` + valid + `,` + valid + `]}]`, ErrDuplicateComponentName},
		{"downlink type", `"downlink":[{"id":0,"payload":[{"name":"a","size":8,"type":"bitmap"}]}]`, ErrInvalidFieldType},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			spec, err := ParseAndValidate([]byte(`{"version":"1.0","typeEui":"70ABC5C1F000A123",` + tt.body + `}`))
			if err != nil {
				t.Fatalf("ParseAndValidate: %v", err)
			}
			err = spec.CheckDefinition()
			if tt.token == "" {
				if err != nil {
					t.Fatalf("CheckDefinition: %v", err)
				}
				return
			}
			var invalid *ValidationError
			if !errors.As(err, &invalid) || invalid.Token != tt.token {
				t.Fatalf("error = %v, want %s", err, tt.token)
			}
		})
	}
}

func TestParseAndValidate_ReferenceWithoutDefinitions(t *testing.T) {
	_, err := ParseAndValidate([]byte(`{"version":"1.0","typeEui":"70ABC5C1F000A123","uplink":[{"id":0,"payload":[{"name":"a","component":"x"}]}]}`))
	var parse *ParseError
	if !errors.As(err, &parse) || parse.Token != ErrComponentRefNotFound {
		t.Fatalf("error = %v, want %s", err, ErrComponentRefNotFound)
	}
}

func TestCryptoValueRoundTrip(t *testing.T) {
	for _, crypto := range []string{`0`, `17`, `"0x11"`, `null`, `""`} {
		var format PayloadFormat
		if err := format.UnmarshalJSON([]byte(`{"id":0,"crypto":` + crypto + `}`)); err != nil {
			t.Fatalf("%s: %v", crypto, err)
		}
		encoded, err := format.MarshalJSON()
		if err != nil || string(encoded) != `{"id":0,"crypto":`+crypto+`}` {
			t.Fatalf("%s became %s (%v)", crypto, encoded, err)
		}
	}
}

func TestFormatName(t *testing.T) {
	for id, want := range map[uint8]string{
		0x00: "default", 0x01: "reserved", 0x7F: "reserved", 0x80: "M-Bus", 0x81: "M-Bus (APL only)", 0x82: "IO-Link",
		0x83: "M-Bus Adaptation Layer", 0x84: "reserved", 0x9F: "reserved", 0xA0: "reserved for mioty technology",
		0xBF: "reserved for mioty technology", 0xC0: "custom", 0xFF: "custom",
	} {
		if got := FormatName(id); got != want {
			t.Errorf("FormatName(%#x) = %q, want %q", id, got, want)
		}
	}
}
