package builders

import (
	"github.com/prometheus/client_golang/prometheus"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/bssci"
	pkgconfig "github.com/Kiloiot/kilo-service-center/KC-Core/pkg/config"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/logger"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/trafficlimit"
	"github.com/Kiloiot/kilo-service-center/pkg/clock"
)

// buildTrafficLimiter builds the per-station frame budget from configuration;
// with the defaults no class has a threshold and frames are only counted.
func buildTrafficLimiter(cfg pkgconfig.TrafficLimitConfig, clk clock.Clock, log logger.Logger) bssci.FrameLimiter {
	observer, err := trafficlimit.NewPrometheusObserver(prometheus.DefaultRegisterer)
	if err != nil {
		log.Fatal(LogTrafficLimiterCreateFailed, logger.Err(err))
	}
	rate := func(c pkgconfig.FrameRateConfig) trafficlimit.Rate {
		return trafficlimit.Rate{PerSecond: c.PerSecond, Burst: c.Burst}
	}
	return trafficlimit.New(map[trafficlimit.Class]trafficlimit.Rate{
		bssci.FrameClassUplink: rate(cfg.Uplink),
		bssci.FrameClassAttach: rate(cfg.Attach),
		bssci.FrameClassReport: rate(cfg.Report),
	}, cfg.Enforce, clk, observer)
}
