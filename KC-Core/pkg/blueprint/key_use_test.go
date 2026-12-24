package blueprint

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestSpecKeyUse(t *testing.T) {
	format := func(crypto string) PayloadFormat { return PayloadFormat{Crypto: crypto} }
	tests := []struct {
		name string
		spec Spec
		want KeyUse
	}{
		{"nothing protected", Spec{Uplink: []PayloadFormat{format("")}}, KeyUse{Known: true}},
		{"fixed key", Spec{Uplink: []PayloadFormat{format("0x01")}}, KeyUse{Known: true, Fixed: true}},
		{"rolling key", Spec{Uplink: []PayloadFormat{format("0x31")}, Downlink: []PayloadFormat{format("0x21")}}, KeyUse{Known: true, Rolling: true}},
		{"both across directions", Spec{Uplink: []PayloadFormat{format("0x31")}, Downlink: []PayloadFormat{format("0x01")}}, KeyUse{Known: true, Rolling: true, Fixed: true}},
		{"unreadable mode counts as none", Spec{Uplink: []PayloadFormat{format("0xFF")}}, KeyUse{Known: true}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, tt.spec.KeyUse())
			assert.Equal(t, tt.want.Rolling && tt.want.Fixed, tt.want.Mixed())
		})
	}
}
