package grpc

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	pb "github.com/Kiloiot/kilo-service-center/KC-Core/api/gen/kilocenter/v1"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

func TestJoinStateWaitsForTheFirstReadingOnTheNewRules(t *testing.T) {
	heard := time.Now()
	cases := map[string]struct {
		endpoint models.EndPoint
		want     pb.EndpointJoinState
	}{
		"not joined":             {models.EndPoint{RulesStatus: models.RulesActive}, pb.EndpointJoinState_ENDPOINT_JOIN_STATE_WAITING_FOR_JOIN},
		"joined, not heard":      {models.EndPoint{RulesStatus: models.RulesActive, SessionNumber: 1}, pb.EndpointJoinState_ENDPOINT_JOIN_STATE_WAITING_FOR_FIRST_READING},
		"joined and heard":       {models.EndPoint{RulesStatus: models.RulesActive, SessionNumber: 1, SessionFirstReadingAt: &heard}, pb.EndpointJoinState_ENDPOINT_JOIN_STATE_JOINED},
		"previous rules, joined": {models.EndPoint{RulesStatus: models.RulesPrevious, SessionNumber: 1}, pb.EndpointJoinState_ENDPOINT_JOIN_STATE_JOINED},
		"pre-attached":           {models.EndPoint{RulesStatus: models.RulesActive, PreAttach: true}, pb.EndpointJoinState_ENDPOINT_JOIN_STATE_NOT_REQUIRED},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, tc.want, joinStateProto(&tc.endpoint))
		})
	}
}
