package trafficlimit

import (
	"fmt"

	"github.com/prometheus/client_golang/prometheus"
)

const (
	frameCounterName  = "kilocenter_station_frames_total"
	frameCounterHelp  = "Frames opened by base stations, by budget class and outcome (admitted, would_refuse, refused)."
	labelClass        = "class"
	labelOutcome      = "outcome"
	errWrapRegisterFM = "register station frame counter"
)

// PrometheusObserver counts each decision by class and outcome, so what
// enforcement would refuse is visible before it is switched on.
type PrometheusObserver struct {
	frames *prometheus.CounterVec
}

// NewPrometheusObserver registers the frame counter with reg.
func NewPrometheusObserver(reg prometheus.Registerer) (*PrometheusObserver, error) {
	frames := prometheus.NewCounterVec(prometheus.CounterOpts{Name: frameCounterName, Help: frameCounterHelp},
		[]string{labelClass, labelOutcome})
	if err := reg.Register(frames); err != nil {
		return nil, fmt.Errorf("%s: %w", errWrapRegisterFM, err)
	}
	return &PrometheusObserver{frames: frames}, nil
}

// Observe counts one frame decision.
func (o *PrometheusObserver) Observe(class Class, outcome Outcome) {
	o.frames.WithLabelValues(string(class), string(outcome)).Inc()
}
