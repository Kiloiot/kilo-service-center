package bssci

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/trafficlimit"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/mioty"
)

// refusingLimiter admits the first allowance frames of a class and records every question.
type refusingLimiter struct {
	allowance int
	asked     []trafficlimit.Class
}

func (r *refusingLimiter) Admit(_ uint64, class trafficlimit.Class) bool {
	r.asked = append(r.asked, class)
	if r.allowance > 0 {
		r.allowance--
		return true
	}
	return false
}

func connectedHarness(t *testing.T, limiter FrameLimiter) *interopHarness {
	t.Helper()
	h := startInteropServerWithSetup(t, EncodingJSON, func(server *Server) {
		server.config.StatusRequestInitialDelay = interopIODeadline * interopQuietStatusFactor
		server.traffic = limiter
	})
	h.writeFrame(connectPayload("1.0.0", hardeningClaimedEUI))
	require.Equal(t, mioty.CmdConnectResponse, frameCommand(h.readFrame()))
	h.writeFrame(map[string]interface{}{"command": mioty.CmdConnectComplete, "opId": int64(0)})
	return h
}

func TestTrafficLimit_AnOperationOverBudgetIsAnsweredWithAnErrorTheStationAcknowledges(t *testing.T) {
	limiter := &refusingLimiter{allowance: 1}
	h := connectedHarness(t, limiter)

	h.writeFrame(map[string]interface{}{"command": mioty.CmdPing, "opId": int64(1)})
	require.Equal(t, mioty.CmdPingResponse, frameCommand(h.readFrame()))

	h.writeFrame(map[string]interface{}{"command": mioty.CmdPing, "opId": int64(2)})
	refusal := h.readFrame()
	require.Equal(t, mioty.CmdError, frameCommand(refusal))
	assert.EqualValues(t, fmt.Sprint(POSIX_EAGAIN), fmt.Sprint(refusal["code"]))
	assert.Equal(t, ResolveErrorMessage(errTrafficLimited), refusal["message"])

	h.writeFrame(map[string]interface{}{"command": mioty.CmdErrorAck, "opId": int64(2)})
	h.writeFrame(map[string]interface{}{"command": mioty.CmdPingComplete, "opId": int64(1)})
	h.writeFrame(map[string]interface{}{"command": mioty.CmdPing, "opId": int64(3)})
	assert.Equal(t, mioty.CmdError, frameCommand(h.readFrame()), "the connection stays open and sequenced after a refusal")
}

func TestTrafficLimit_AcknowledgmentsAreNeverChargedOrRefused(t *testing.T) {
	limiter := &refusingLimiter{allowance: 1}
	h := connectedHarness(t, limiter)
	h.writeFrame(map[string]interface{}{"command": mioty.CmdPing, "opId": int64(1)})
	require.Equal(t, mioty.CmdPingResponse, frameCommand(h.readFrame()))

	h.writeFrame(map[string]interface{}{"command": mioty.CmdPingComplete, "opId": int64(1)})
	h.writeFrame(map[string]interface{}{"command": mioty.CmdPing, "opId": int64(2)})
	require.Equal(t, mioty.CmdError, frameCommand(h.readFrame()))

	assert.Equal(t, []trafficlimit.Class{FrameClassReport, FrameClassReport}, limiter.asked,
		"only the two opening pings were charged; the completion was not asked about")
}

func TestChargedFrameClasses_OnlyOpeningCommandsCarryABudget(t *testing.T) {
	for command := range chargedFrameClass {
		assert.Equal(t, roleOpens, newTestRegistry(t).role(command), command)
	}
}

func newTestRegistry(t *testing.T) *commandRegistry {
	t.Helper()
	registry, err := newCommandRegistry(commandTable, commandDirectionMap)
	require.NoError(t, err)
	return registry
}
