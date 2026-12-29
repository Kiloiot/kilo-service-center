package models

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/mioty"
)

var (
	stationA = []byte{1, 1, 1, 1, 1, 1, 1, 1}
	stationB = []byte{2, 2, 2, 2, 2, 2, 2, 2}
	t0       = time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC)
)

func hashOf(data string) []byte { return ContentHash(nil, []byte(data)) }

func arrival(bs []byte, rx int64, data string, stored ...StoredTransmission) *ArrivalContext {
	return &ArrivalContext{StationSessionID: 1, OpID: 5, BsEUI: bs, RxTime: rx, ContentHash: hashOf(data), Now: t0, Transmissions: stored}
}

func open(copies ...StoredCopy) StoredTransmission {
	return StoredTransmission{Transmission: Transmission{ID: 7, Status: TransmissionOpen}, Copies: copies}
}

func settled(at time.Time, copies ...StoredCopy) StoredTransmission {
	return StoredTransmission{Transmission: Transmission{ID: 7, Status: TransmissionSettled, SettledAt: &at, IsAccepted: true}, Copies: copies}
}

func TestMatchingOrder(t *testing.T) {
	first := StoredCopy{BsEUI: stationA, RxTime: 100, ContentHash: hashOf("a"), IsWinner: true}
	cases := []struct {
		name string
		in   *ArrivalContext
		want ArrivalKind
	}{
		{"nothing stored", arrival(stationA, 100, "a"), ArrivalNew},
		{"another station joins an open transmission", arrival(stationB, 100, "a", open(first)), ArrivalJoined},
		{"different content joins too", arrival(stationB, 100, "b", open(first)), ArrivalJoined},
		{"same station at another time is a repeat", arrival(stationA, 200, "a", open(first)), ArrivalRepeat},
		{"same content after decision is a late reception", arrival(stationB, 100, "a", settled(t0.Add(-time.Second), first)), ArrivalLate},
		{"different content after decision is a diagnostic", arrival(stationB, 100, "b", settled(t0.Add(-time.Second), first)), ArrivalDiagnostic},
		{"same content beyond the late window is a diagnostic", arrival(stationB, 100, "a", settled(t0.Add(-mioty.LateReceptionWindow-time.Second), first)), ArrivalDiagnostic},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, ArrivalOrder{}.Match(tc.in).Kind)
		})
	}
}

func TestMatchingRetryGetsStoredAnswer(t *testing.T) {
	in := arrival(stationA, 100, "a")
	in.Answer = &StationAnswer{}
	assert.Equal(t, ArrivalRetry, ArrivalOrder{}.Match(in).Kind)
}

func TestRepeatSkipsTheTransmissionTheStationAlreadyHeard(t *testing.T) {
	heard := StoredCopy{BsEUI: stationA, RxTime: 100, ContentHash: hashOf("a")}
	other := open()
	other.ID = 8
	match := ArrivalOrder{}.Match(arrival(stationA, 200, "a", open(heard), other))
	assert.Equal(t, ArrivalJoined, match.Kind)
	assert.EqualValues(t, 8, match.Transmission.ID)
}

func TestAnUnacceptedDecisionDoesNotCloseTheNumberForAnotherContent(t *testing.T) {
	stored := settled(t0.Add(-time.Second), StoredCopy{BsEUI: stationA, RxTime: 1, ContentHash: hashOf("false"), IsWinner: false})
	stored.IsAccepted = false

	match := ArrivalOrder{}.Match(arrival(stationB, 2, "real", stored))

	assert.Equal(t, ArrivalNew, match.Kind)
}

func TestAnUnacceptedDecisionStillRecognizesTheSameContent(t *testing.T) {
	stored := settled(t0.Add(-time.Second), StoredCopy{BsEUI: stationA, RxTime: 1, ContentHash: hashOf("same"), IsWinner: true})
	stored.IsAccepted = false

	match := ArrivalOrder{}.Match(arrival(stationB, 2, "same", stored))

	assert.Equal(t, ArrivalLate, match.Kind)
}

func TestAnAcceptedReadingStillClosesTheNumberForAnotherContent(t *testing.T) {
	stored := settled(t0.Add(-time.Second), StoredCopy{BsEUI: stationA, RxTime: 1, ContentHash: hashOf("real"), IsWinner: true})
	stored.IsAccepted = true

	match := ArrivalOrder{}.Match(arrival(stationB, 2, "other", stored))

	assert.Equal(t, ArrivalDiagnostic, match.Kind)
}

func TestACopyJoinsTheOpenTransmissionBeforeAnyDecidedOne(t *testing.T) {
	decided := settled(t0.Add(-time.Second), StoredCopy{BsEUI: stationA, RxTime: 1, ContentHash: hashOf("false")})
	decided.IsAccepted = false
	decided.ID = 6
	opened := open(StoredCopy{BsEUI: stationA, RxTime: 5, ContentHash: hashOf("real")})
	opened.ID = 9

	match := ArrivalOrder{}.Match(arrival(stationB, 2, "false", decided, opened))

	assert.Equal(t, ArrivalJoined, match.Kind)
	assert.EqualValues(t, 9, match.Transmission.ID)
}
