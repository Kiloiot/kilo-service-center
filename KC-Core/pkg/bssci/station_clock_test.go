package bssci

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	clockOneWay      = 100 * time.Millisecond
	clockStationFast = 3 * time.Second
)

func TestStationClock_NewConnectionHasNoSample(t *testing.T) {
	_, ok := (&Session{}).ClockSample()
	assert.False(t, ok)
}

func TestStationClock_AnswerToOwnRequestGivesSample(t *testing.T) {
	session := &Session{}
	sent := time.Unix(1000, 0)
	session.clockSamples.requested(-1, sent)
	received := sent.Add(2 * clockOneWay)
	station := sent.Add(clockOneWay).Add(clockStationFast)

	session.clockSamples.answered(-1, received, station.UnixNano())

	sample, ok := session.ClockSample()
	require.True(t, ok)
	assert.Equal(t, clockStationFast, sample.Offset)
	assert.Equal(t, clockOneWay, sample.Uncertainty)
	assert.Equal(t, received, sample.TakenAt)
}

func TestStationClock_AnswerToUnknownRequestGivesNoSample(t *testing.T) {
	session := &Session{}
	session.clockSamples.answered(-7, time.Unix(1000, 0), time.Unix(1000, 0).UnixNano())
	_, ok := session.ClockSample()
	assert.False(t, ok)
}

func TestStationClock_RepeatedAnswerKeepsNewestSample(t *testing.T) {
	session := &Session{}
	sent := time.Unix(1000, 0)
	session.clockSamples.requested(-1, sent)
	session.clockSamples.answered(-1, sent.Add(time.Second), sent.UnixNano())
	first, _ := session.ClockSample()
	session.clockSamples.answered(-1, sent.Add(time.Hour), sent.UnixNano())
	again, _ := session.ClockSample()
	assert.Equal(t, first, again)
}

func TestStationClock_UnansweredRequestsAreBounded(t *testing.T) {
	var clock stationClock
	for i := int64(0); i < 3*maxUnansweredStatusRequests; i++ {
		clock.requested(-i, time.Unix(1000, 0))
	}
	assert.LessOrEqual(t, len(clock.sent), maxUnansweredStatusRequests)
}

func TestStatusAnswer_SamplesTheClockOfTheConnection(t *testing.T) {
	server, session, _ := newPingServer(t, &stationEventLog{})
	_, ok := session.ClockSample()
	require.False(t, ok)

	opID, err := server.requestPeriodicStatus(session)
	require.NoError(t, err)
	answerStatus(t, server, session, opID)

	_, ok = session.ClockSample()
	assert.True(t, ok)
}
