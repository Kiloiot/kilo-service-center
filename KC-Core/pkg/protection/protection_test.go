package protection

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/blueprint"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

func format(id uint8, crypto string) blueprint.PayloadFormat {
	return blueprint.PayloadFormat{FormatID: id, Crypto: crypto}
}

func spec(uplink, downlink []blueprint.PayloadFormat) *blueprint.Spec {
	return &blueprint.Spec{Uplink: uplink, Downlink: downlink}
}

func policy(p models.UnprotectedPolicy) *models.UnprotectedPolicy { return &p }

func TestDecide(t *testing.T) {
	s := spec(
		[]blueprint.PayloadFormat{format(0, "17"), format(1, "0"), format(2, ""), format(3, "99"), format(4, "0x41"), format(5, "1")},
		[]blueprint.PayloadFormat{format(0, "0x41"), format(1, "0")},
	)
	cases := []struct {
		name   string
		facts  Facts
		accept bool
		reason models.HoldReason
		mode   blueprint.CryptoMode
	}{
		{"protected, checked", Facts{Direction: Uplink, Spec: s, FormatID: 0, Checked: true}, true, "", blueprint.CryptoModeAuthenticity},
		{"protected, not checked", Facts{Direction: Uplink, Spec: s, FormatID: 0}, false, models.HoldProtectionWithheld, blueprint.CryptoModeAuthenticity},
		{"agnosticity downlink, ready", Facts{Direction: Downlink, Spec: s, FormatID: 0, Checked: true}, true, "", blueprint.CryptoModeAgnosticity},
		{"agnosticity downlink, no sealer or key", Facts{Direction: Downlink, Spec: s, FormatID: 0}, false, models.HoldProtectionWithheld, blueprint.CryptoModeAgnosticity},
		{"no definition", Facts{Direction: Downlink, FormatID: 0, Checked: true}, false, models.HoldNoDefinition, 0},
		{"format not defined", Facts{Direction: Downlink, Spec: s, FormatID: 9, Checked: true}, false, models.HoldUnknownFormat, 0},
		{"invalid mode", Facts{Direction: Uplink, Spec: s, FormatID: 3, Checked: true}, false, models.HoldInvalidMode, 0},
		{"unprotected, no policy", Facts{Direction: Uplink, Spec: s, FormatID: 1, Checked: true}, false, models.HoldProtectionWithheld, blueprint.CryptoModeNone},
		{"unprotected, withhold", Facts{Direction: Uplink, Spec: s, FormatID: 1, Policy: policy(models.UnprotectedWithhold), Checked: true}, false, models.HoldProtectionWithheld, blueprint.CryptoModeNone},
		{"unprotected, deliver", Facts{Direction: Uplink, Spec: s, FormatID: 1, Policy: policy(models.UnprotectedDeliver), Checked: true}, true, "", blueprint.CryptoModeNone},
		{"missing mode reads as unprotected", Facts{Direction: Uplink, Spec: s, FormatID: 2, Policy: policy(models.UnprotectedDeliver), Checked: true}, true, "", blueprint.CryptoModeNone},
		{"missing mode, no policy", Facts{Direction: Uplink, Spec: s, FormatID: 2, Checked: true}, false, models.HoldProtectionWithheld, blueprint.CryptoModeNone},
		{"confidentiality alone does not protect", Facts{Direction: Uplink, Spec: s, FormatID: 5, Checked: true}, false, models.HoldProtectionWithheld, blueprint.CryptoModeConfidentiality},
		{"confidentiality alone needs the delivery decision", Facts{Direction: Uplink, Spec: s, FormatID: 5, Policy: policy(models.UnprotectedDeliver)}, true, "", blueprint.CryptoModeConfidentiality},
		{"unprotected downlink delivers only by policy", Facts{Direction: Downlink, Spec: s, FormatID: 1, Policy: policy(models.UnprotectedDeliver), Checked: true}, true, "", blueprint.CryptoModeNone},
	}
	for _, tc := range cases {
		got := Decide(tc.facts)
		assert.Equal(t, tc.accept, got.Accepted, tc.name)
		assert.Equal(t, tc.reason, got.Reason, tc.name)
		if tc.mode != 0 || tc.accept {
			assert.Equal(t, tc.mode, got.Mode, tc.name)
		}
	}
}

func TestSummarize(t *testing.T) {
	protected := []blueprint.PayloadFormat{format(0, "17"), format(1, "0x41")}
	cases := []struct {
		name   string
		spec   *blueprint.Spec
		policy *models.UnprotectedPolicy
		want   State
	}{
		{"no definition", nil, nil, StateUnspecified},
		{"no formats", spec(nil, nil), nil, StateUnspecified},
		{"all protected", spec(protected, protected), nil, StateProtected},
		{"one unprotected, delivered", spec(append([]blueprint.PayloadFormat{format(2, "0")}, protected...), nil), policy(models.UnprotectedDeliver), StateUnprotected},
		{"one unprotected, withheld", spec(append([]blueprint.PayloadFormat{format(2, "0")}, protected...), nil), policy(models.UnprotectedWithhold), StateWithheld},
		{"one unprotected, no policy", spec(nil, append([]blueprint.PayloadFormat{format(2, "")}, protected...)), nil, StateWithheld},
		{"invalid mode", spec([]blueprint.PayloadFormat{format(0, "99")}, nil), policy(models.UnprotectedDeliver), StateWithheld},
	}
	for _, tc := range cases {
		assert.Equal(t, tc.want, Summarize(tc.spec, tc.policy), tc.name)
	}
}

func TestAdmit(t *testing.T) {
	deliver, withhold := models.UnprotectedDeliver, models.UnprotectedWithhold
	assert.True(t, Admit(true, true, nil))
	assert.False(t, Admit(true, false, &deliver), "a policy never admits data whose protection was not proven")
	assert.False(t, Admit(false, false, nil))
	assert.False(t, Admit(false, false, &withhold))
	assert.True(t, Admit(false, false, &deliver))
}
