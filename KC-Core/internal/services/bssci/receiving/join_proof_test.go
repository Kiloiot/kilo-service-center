package receiving

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/mioty"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

const provenJoin = int64(40)

// provingInput is a transmission of the session after the present one, whose only copy proves a join in the given state.
func provingInput(status models.JoinStatus) *models.SettlementInput {
	proving := candidate(1, models.CheckValidSignature, true, 0, "aa")
	id := provenJoin
	proving.ProvenJoinID = &id
	in := input(proving)
	in.Transmission.SessionNumber = in.Endpoint.SessionNumber + 1
	in.Joins = map[int64]models.JoinStatus{provenJoin: status}
	return in
}

func TestAReadingUnderAReservedJoinCompletesIt(t *testing.T) {
	plan := decide(t, provingInput(models.JoinReserved))

	assert.Equal(t, models.TransmissionSettled, plan.Status)
	assert.Equal(t, int64(1), plan.WinnerID)
	assert.Equal(t, provenJoin, plan.CompletesJoinID)
}

func TestAReadingUnderACompletedJoinIsAnOrdinaryReading(t *testing.T) {
	in := provingInput(models.JoinCompleted)
	in.Endpoint.SessionNumber = in.Transmission.SessionNumber

	plan := decide(t, in)

	assert.Equal(t, int64(1), plan.WinnerID)
	assert.Zero(t, plan.CompletesJoinID)
}

func TestAReadingUnderAnEndedJoinIsUnresolvedAndUsesNothing(t *testing.T) {
	for _, status := range []models.JoinStatus{models.JoinCancelled, models.JoinReplaced} {
		plan := decide(t, provingInput(status))

		assert.Equal(t, models.TransmissionUnresolved, plan.Status, string(status))
		assert.Equal(t, mioty.WithheldOldSessionNoProof, plan.Reason)
		assert.Zero(t, plan.WinnerID)
		assert.Empty(t, plan.Uses)
		assert.Zero(t, plan.CompletesJoinID)
	}
}

func TestTheFirstNumberOfANewSessionIsNotHeldAgainstTheOldSessionsHistory(t *testing.T) {
	in := provingInput(models.JoinReserved)
	floor := int64(100)
	in.Network = models.CounterState{History: models.CounterHistoryKnown, Floor: &floor}

	plan := decide(t, in)

	assert.Equal(t, int64(1), plan.WinnerID, "the old session's floor does not apply to the session the join opens")
}

func TestARejectedNumberUnderAReservedJoinLeavesItReserved(t *testing.T) {
	in := provingInput(models.JoinReserved)
	in.Candidates[0].CheckStatus = models.CheckInvalidSignature

	plan := decide(t, in)

	assert.Zero(t, plan.CompletesJoinID)
	assert.Zero(t, plan.WinnerID)
}
