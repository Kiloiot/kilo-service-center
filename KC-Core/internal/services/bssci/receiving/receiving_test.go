package receiving

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/mioty"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

var (
	t0 = time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC)
)

func hashOf(data string) []byte { return models.ContentHash(nil, []byte(data)) }

func TestNetworkCounter(t *testing.T) {
	floor := int64(10)
	bitmap := make([]byte, models.CounterBlockBits/8)
	bitmap[12/8] |= 1 << (12 % 8)
	known := models.CounterState{History: models.CounterHistoryKnown, Floor: &floor}
	counter := NewNetworkCounter(known, map[int64][]byte{0: bitmap})

	assert.ErrorIs(t, counter.Accept(10), ErrNumberBelowRecord)
	assert.ErrorIs(t, counter.Accept(12), ErrNumberUsed)
	assert.NoError(t, counter.Accept(11), "an unused number below the highest is accepted")
	assert.NoError(t, counter.Accept(13))
	assert.ErrorIs(t, NewNetworkCounter(models.CounterState{History: models.CounterHistoryUnknown}, nil).Accept(1), ErrHistoryUnknown)
	assert.NoError(t, NewNetworkCounter(models.CounterState{History: models.CounterHistoryEmpty}, nil).Accept(0))
}

func TestApplicationCounterOnlyUpward(t *testing.T) {
	highest := int64(5)
	counter := NewApplicationCounter(&models.CounterState{History: models.CounterHistoryKnown, Highest: &highest})
	assert.ErrorIs(t, counter.Accept(5), ErrCounterNotAbove)
	assert.ErrorIs(t, counter.Accept(4), ErrCounterNotAbove)
	assert.NoError(t, counter.Accept(6))
	assert.NoError(t, NewApplicationCounter(nil).Accept(0), "a new key starts without history")
}

func candidate(id int64, check models.CheckStatus, own bool, arrived time.Duration, data string) models.Candidate {
	return models.Candidate{
		StoredCopy: models.StoredCopy{ID: id, CheckStatus: check, IsOwnStation: own, ArrivedAt: t0.Add(arrived), ContentHash: hashOf(data)},
		UserData:   []byte(data),
	}
}

func input(candidates ...models.Candidate) *models.SettlementInput {
	return &models.SettlementInput{
		Transmission: models.Transmission{TenantID: 1, EndpointID: 2, PacketCnt: 12},
		Candidates:   candidates,
		Network:      models.CounterState{History: models.CounterHistoryEmpty},
	}
}

func decide(t *testing.T, in *models.SettlementInput) *models.SettlementPlan {
	plan, err := NewSettler(nil).Decide(in)
	require.NoError(t, err)
	return plan
}

func TestChoiceOrder(t *testing.T) {
	cases := []struct {
		name string
		in   *models.SettlementInput
		want int64
	}{
		{"valid signature beats the earlier unsigned copy",
			input(candidate(1, models.CheckUnsigned, true, 0, "a"), candidate(2, models.CheckValidSignature, false, time.Millisecond, "b")), 2},
		{"own station beats the earlier foreign one",
			input(candidate(1, models.CheckValidSignature, false, 0, "a"), candidate(2, models.CheckValidSignature, true, time.Millisecond, "a")), 2},
		{"first arrival wins otherwise",
			input(candidate(2, models.CheckValidSignature, false, time.Millisecond, "a"), candidate(1, models.CheckValidSignature, false, 0, "b")), 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			plan := decide(t, tc.in)
			assert.Equal(t, tc.want, plan.WinnerID)
			assert.Equal(t, models.TransmissionSettled, plan.Status)
		})
	}
}

func TestInvalidSignatureNeverWins(t *testing.T) {
	plan := decide(t, input(candidate(1, models.CheckInvalidSignature, true, 0, "a")))
	assert.Zero(t, plan.WinnerID)
	assert.Equal(t, mioty.WithheldInvalidSignature, plan.Withheld[1])
}

func TestUsedNumberDropsEveryCopyOfAProtectedEndpoint(t *testing.T) {
	in := input(candidate(1, models.CheckValidSignature, true, 0, "a"), candidate(2, models.CheckValidSignature, false, 0, "a"))
	bitmap := make([]byte, models.CounterBlockBits/8)
	bitmap[12/8] |= 1 << (12 % 8)
	in.NetworkUsed = map[int64][]byte{0: bitmap}
	plan := decide(t, in)
	assert.Zero(t, plan.WinnerID)
	assert.Empty(t, plan.Uses)
	assert.Equal(t, mioty.WithheldNumberUsed, plan.Withheld[1])
}

func TestAcknowledgementIsIndependentOfThePayload(t *testing.T) {
	ack := candidate(1, models.CheckValidSignature, true, 0, "")
	ack.IsDlAck = true
	plan := decide(t, input(ack))
	assert.True(t, plan.Acknowledges)
	zero := input(ack)
	zero.Transmission.PacketCnt = 0
	assert.False(t, decide(t, zero).Acknowledges, "number zero acknowledges nothing")
}

func TestUnreadableCopyIsAReadingWithoutValuesAndUsesNothing(t *testing.T) {
	plan := decide(t, input(candidate(1, models.CheckUnreadable, true, 0, "a")))
	assert.EqualValues(t, 1, plan.WinnerID)
	assert.False(t, plan.HasValues)
	assert.Empty(t, plan.Uses)
	assert.False(t, plan.Acknowledges)
	assert.Equal(t, mioty.WithheldUnreadable, plan.Reason)
}

func TestUnprotectedNeedsApproval(t *testing.T) {
	in := input(candidate(1, models.CheckUnsigned, true, 0, "a"))
	assert.False(t, decide(t, in).HasValues)
	in.Endpoint.UnprotectedPolicy = string(models.UnprotectedDeliver)
	assert.True(t, decide(t, in).HasValues)
}

func TestUnknownHistoryHoldsProtectedReadings(t *testing.T) {
	in := input(candidate(1, models.CheckValidSignature, true, 0, "a"))
	in.Network.History = models.CounterHistoryUnknown
	plan := decide(t, in)
	assert.Zero(t, plan.WinnerID)
	assert.Equal(t, mioty.WithheldHistoryUnknown, plan.Withheld[1])
}

func TestMovedDeviceWithoutProofIsUnresolved(t *testing.T) {
	in := input(candidate(1, models.CheckUnsigned, true, 0, "a"))
	in.Endpoint.UnprotectedPolicy = string(models.UnprotectedDeliver)
	in.Endpoint.SessionNumber = 4
	plan := decide(t, in)
	assert.Equal(t, models.TransmissionUnresolved, plan.Status)
	assert.Zero(t, plan.WinnerID)
}

func TestRemovedEndpointIsUnresolvedEvenWithAValidSignature(t *testing.T) {
	in := input(candidate(1, models.CheckValidSignature, true, 0, "a"))
	in.Transmission.EndpointID = 0
	plan := decide(t, in)
	assert.Equal(t, models.TransmissionUnresolved, plan.Status)
	assert.Zero(t, plan.WinnerID)
	assert.Empty(t, plan.Uses)
}

func TestUnprotectedWithheldReadingKeepsNoBytesAndGoesToNoApplicationCenter(t *testing.T) {
	in := input(models.Candidate{ID: 1, CheckStatus: models.CheckUnsigned, UserData: []byte{1, 2}})
	in.Endpoint.UnprotectedPolicy = "withhold"
	plan, err := NewSettler([]models.DeliveryChannel{models.DeliveryChannelSCACI, models.DeliveryChannelMQTT}).Decide(in)

	require.NoError(t, err)
	assert.True(t, plan.WithholdsData)
	assert.NotContains(t, plan.Channels, models.DeliveryChannelSCACI)
}

func TestAReadingOfAnotherSessionAcknowledgesNothing(t *testing.T) {
	in := input(candidate(1, models.CheckValidSignature, true, 0, "aa"))
	in.Candidates[0].IsDlAck = true
	assert.True(t, decide(t, in).Acknowledges)

	in.Transmission.SessionNumber = in.Endpoint.SessionNumber + 1

	assert.False(t, decide(t, in).Acknowledges)
}
