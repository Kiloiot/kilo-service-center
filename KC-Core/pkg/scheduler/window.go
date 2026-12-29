package scheduler

import "time"

// Radio timing of the uplink-to-downlink window (radio protocol 1.1.1, §3.6.1 and Tables 4-1 and 4-2).
const (
	windowDelaySymbols = 16384
	// uplinkSymbolRate is the symbol rate of the uplink modes in symbols per second.
	uplinkSymbolRate = 2380.371
	// uplinkBurst is the duration of one uplink radio burst.
	uplinkBurst = 15124 * time.Microsecond
	// StationClockDrift is the base station crystal tolerance, ±5 ppm, as a fraction of elapsed time.
	StationClockDrift = 5e-6
	// halves splits a round trip, and a burst, into the two halves of its midpoint.
	halves = 2
)

var windowDelay = func() time.Duration {
	symbols := float64(windowDelaySymbols)
	return time.Duration(symbols / uplinkSymbolRate * float64(time.Second))
}()

// Uplink modes whose burst length is known; any other mode gives no provable window.
var uplinkBurstModes = map[string]struct{}{"ulp": {}, "ulp-rep": {}, "ulp-ll": {}}

// ClockSample is one reading of a base station's clock against the server's.
type ClockSample struct {
	// Offset is the station clock minus the server clock at the sample.
	Offset time.Duration
	// Uncertainty is half the round trip of the request that took the sample.
	Uncertainty time.Duration
	// TakenAt is the server time the answer arrived.
	TakenAt time.Time
}

// SampleClock builds a sample from a request sent at sent, answered at received with the station's time (Unix
// nanoseconds); the answer is taken to be made at the midpoint of the round trip.
func SampleClock(sent, received time.Time, stationUnixNano int64) ClockSample {
	round := received.Sub(sent)
	midpoint := sent.Add(round / halves)
	return ClockSample{
		Offset:      time.Unix(0, stationUnixNano).Sub(midpoint),
		Uncertainty: round / halves,
		TakenAt:     received,
	}
}

// WindowInputs is everything the time of a downlink window depends on.
type WindowInputs struct {
	// RxTime is the station time of the center of the uplink's last subpacket, Unix nanoseconds.
	RxTime int64
	// Mode is the radio mode of the uplink.
	Mode   string
	Sample ClockSample
	// Now is the server time the check is made at.
	Now time.Time
	// Transport is the time to carry the command to the station; Lead the safety margin of the station.
	Transport time.Duration
	Lead      time.Duration
	// MaxSampleAge is the oldest clock sample that still counts.
	MaxSampleAge time.Duration
}

// WindowOpens is the server time the endpoint starts listening: 16384 symbols after the end of the uplink.
func WindowOpens(in WindowInputs) (time.Time, error) {
	if _, known := uplinkBurstModes[in.Mode]; !known || in.RxTime == 0 || in.Sample.TakenAt.IsZero() {
		return time.Time{}, ErrWindowNotProvable
	}
	endOfUplink := time.Unix(0, in.RxTime).Add(uplinkBurst / halves)
	return endOfUplink.Add(windowDelay).Add(-in.Sample.Offset), nil
}

// LatestHandover is the last server time a command can be handed to the station and still make the window.
func LatestHandover(in WindowInputs) (time.Time, error) {
	opens, err := WindowOpens(in)
	if err != nil {
		return time.Time{}, err
	}
	age := in.Now.Sub(in.Sample.TakenAt)
	if in.MaxSampleAge <= 0 || age < 0 || age > in.MaxSampleAge {
		return time.Time{}, ErrWindowNotProvable
	}
	drift := time.Duration(float64(age) * StationClockDrift)
	return opens.Add(-(in.Transport + in.Lead + in.Sample.Uncertainty + drift)), nil
}
