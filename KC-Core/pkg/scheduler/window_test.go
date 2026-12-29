package scheduler

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var (
	windowEpoch = time.Date(2026, 12, 24, 3, 0, 0, 0, time.UTC)
	// rxTime is the center of the last subpacket, as station time in nanoseconds.
	windowRx = windowEpoch.UnixNano()
)

const (
	sampleUncertainty = 10 * time.Millisecond
	sampleAge         = 2 * time.Minute
	maxSampleAge      = 10 * time.Minute
	transportTime     = 50 * time.Millisecond
	leadTime          = 100 * time.Millisecond
	// burstLength is the uplink burst of radio protocol Table 4-1.
	burstLength = 15124 * time.Microsecond
	// symbolsDelay is 16384 symbols at 2380.371 symbols per second, in nanoseconds.
	symbolsDelay = time.Duration(6882963000)
	// delayTolerance absorbs the rounding of the symbol rate.
	delayTolerance = 10 * time.Microsecond
	// driftOfSampleAge is 5 ppm of sampleAge.
	driftOfSampleAge = 600 * time.Microsecond
	olderBy          = 5 * time.Minute
	stationAhead     = 3 * time.Second
	roundTrip        = 40 * time.Millisecond
	stationLead      = 5 * time.Second
	// unset is a field left at its zero value.
	unset            = 0
	secondsOfOffset  = 6.89
	secondsTolerance = 0.01
)

func exactInputs() WindowInputs {
	taken := windowEpoch.Add(time.Minute)
	return WindowInputs{
		RxTime:       windowRx,
		Mode:         "ulp",
		Sample:       ClockSample{Uncertainty: sampleUncertainty, TakenAt: taken},
		Now:          taken.Add(sampleAge),
		Transport:    transportTime,
		Lead:         leadTime,
		MaxSampleAge: maxSampleAge,
	}
}

func TestWindowOpensSixteenThousandSymbolsAfterTheEndOfTheUplink(t *testing.T) {
	in := exactInputs()
	opens, err := WindowOpens(in)
	require.NoError(t, err)
	// Radio protocol 1.1.1 §3.6.1: 16384 symbols of 1/2380.371 s after the end of the uplink,
	// which is half a burst (Table 4-1, 15.124 ms) after the center of its last subpacket.
	wantStationOffset := burstLength/2 + symbolsDelay
	assert.InDelta(t, float64(wantStationOffset), float64(opens.Sub(windowEpoch)), float64(delayTolerance))
	assert.InDelta(t, secondsOfOffset, opens.Sub(windowEpoch).Seconds(), secondsTolerance)
}

func TestLatestHandoverAllowsForTransportLeadUncertaintyAndDrift(t *testing.T) {
	in := exactInputs()
	opens, err := WindowOpens(in)
	require.NoError(t, err)
	latest, err := LatestHandover(in)
	require.NoError(t, err)
	drift := time.Duration(float64(sampleAge) * StationClockDrift)
	assert.Equal(t, opens.Add(-(in.Transport + in.Lead + in.Sample.Uncertainty + drift)), latest)
	assert.Equal(t, driftOfSampleAge, drift, "5 ppm of two minutes")
}

func TestLatestHandoverShrinksWithTheAgeOfTheSample(t *testing.T) {
	young, _ := LatestHandover(exactInputs())
	in := exactInputs()
	in.Now = in.Now.Add(olderBy)
	older, err := LatestHandover(in)
	require.NoError(t, err)
	assert.Less(t, older, young)
}

func TestStationOffsetMovesTheWindowToServerTime(t *testing.T) {
	plain, _ := WindowOpens(exactInputs())
	in := exactInputs()
	in.Sample.Offset = stationAhead
	shifted, err := WindowOpens(in)
	require.NoError(t, err)
	assert.Equal(t, -stationAhead, shifted.Sub(plain), "a station clock 3 s ahead reads a time 3 s earlier on the server")
}

func TestWindowNotProvable(t *testing.T) {
	cases := map[string]func(*WindowInputs){
		"unknown mode":   func(in *WindowInputs) { in.Mode = "er" },
		"empty mode":     func(in *WindowInputs) { in.Mode = "" },
		"no sample":      func(in *WindowInputs) { in.Sample = ClockSample{} },
		"stale sample":   func(in *WindowInputs) { in.MaxSampleAge = time.Second },
		"future sample":  func(in *WindowInputs) { in.Now = in.Sample.TakenAt.Add(-time.Second) },
		"zero rx time":   func(in *WindowInputs) { in.RxTime = unset },
		"no max age set": func(in *WindowInputs) { in.MaxSampleAge = unset },
	}
	for name, mutate := range cases {
		in := exactInputs()
		mutate(&in)
		_, err := LatestHandover(in)
		assert.ErrorIs(t, err, ErrWindowNotProvable, name)
	}
}

func TestEveryUplinkModeShareTheBurst(t *testing.T) {
	for _, mode := range []string{"ulp", "ulp-rep", "ulp-ll"} {
		in := exactInputs()
		in.Mode = mode
		_, err := WindowOpens(in)
		assert.NoError(t, err, mode)
	}
}

func TestClockOffsetUsesTheMidpointOfTheRoundTrip(t *testing.T) {
	sent := windowEpoch
	received := windowEpoch.Add(roundTrip)
	// The station answered with its time at the midpoint, 5 s ahead of the server.
	stationNow := windowEpoch.Add(roundTrip/2 + stationLead).UnixNano()
	sample := SampleClock(sent, received, stationNow)
	assert.Equal(t, roundTrip/2, sample.Uncertainty)
	assert.Equal(t, received, sample.TakenAt)
	assert.Equal(t, stationLead, sample.Offset)
}
