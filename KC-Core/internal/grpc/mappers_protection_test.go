package grpc

import (
	"testing"

	"github.com/stretchr/testify/assert"

	pb "github.com/Kiloiot/kilo-service-center/KC-Core/api/gen/kilocenter/v1"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

func TestEndpointToProto_ProtectionState(t *testing.T) {
	snapshot := func(spec string) []byte {
		return []byte(`{"spec_json":` + spec + `,"source_blueprint_id":"x"}`)
	}
	const head = `{"version":"1.0","typeEui":"70b3d5677000000a"`
	protected := snapshot(head + `,"uplink":[{"id":0,"crypto":17,"payload":[]}]}`)
	unprotected := snapshot(head + `,"uplink":[{"id":0,"crypto":0,"payload":[]}]}`)
	deliver, withhold := models.UnprotectedDeliver, models.UnprotectedWithhold
	tests := []struct {
		name     string
		snapshot []byte
		rules    models.RulesStatus
		policy   *models.UnprotectedPolicy
		want     pb.ProtectionState
	}{
		{name: "no snapshot", want: pb.ProtectionState_PROTECTION_STATE_UNSPECIFIED},
		{name: "malformed snapshot", snapshot: []byte(`{nope`), want: pb.ProtectionState_PROTECTION_STATE_UNSPECIFIED},
		{name: "no formats", snapshot: snapshot(head + `}`), want: pb.ProtectionState_PROTECTION_STATE_UNSPECIFIED},
		{name: "all protected", snapshot: protected, rules: models.RulesActive, want: pb.ProtectionState_PROTECTION_STATE_PROTECTED},
		{name: "previous rules withhold nothing", snapshot: unprotected, rules: models.RulesPrevious, want: pb.ProtectionState_PROTECTION_STATE_UNPROTECTED},
		{name: "draining follows the previous rules", snapshot: unprotected, rules: models.RulesDraining, want: pb.ProtectionState_PROTECTION_STATE_UNPROTECTED},
		{name: "new rules without a decision withhold", snapshot: unprotected, rules: models.RulesActive, want: pb.ProtectionState_PROTECTION_STATE_WITHHELD},
		{name: "new rules, approved deliver", snapshot: unprotected, rules: models.RulesActive, policy: &deliver, want: pb.ProtectionState_PROTECTION_STATE_UNPROTECTED},
		{name: "new rules, approved withhold", snapshot: unprotected, rules: models.RulesActive, policy: &withhold, want: pb.ProtectionState_PROTECTION_STATE_WITHHELD},
	}
	svc := testCoreService(coreFields{log: &mockLogger{}})
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			endpoint := &models.EndPoint{
				EUI: models.EUIFromString("0123456789abcdef"), TenantID: 1, BlueprintSnapshot: tt.snapshot,
				RulesStatus: tt.rules, UnprotectedPolicy: tt.policy,
			}
			assert.Equal(t, tt.want, endpointToProto(endpoint, svc.endpointActivityWindow, svc.clock.Now()).ProtectionState)
		})
	}
}
