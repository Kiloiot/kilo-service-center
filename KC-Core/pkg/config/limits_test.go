package config

import (
	"testing"
)

func TestLoad_TheDefaultsCountStationsAndFramesAndRefuseNothing(t *testing.T) {
	clearSCEUIEnv(t)
	cfg, err := Load(writeSCEUIConfig(t, ""))
	if err != nil {
		t.Fatalf("Load() error: %v", err)
	}
	if cfg.General.StationLimitPerCompany != 0 {
		t.Errorf("general.station_limit_per_company = %d, want 0 (count only)", cfg.General.StationLimitPerCompany)
	}
	limit := cfg.Protocol.TrafficLimit
	if limit.Enforce || limit.Uplink.PerSecond != 0 || limit.Attach.PerSecond != 0 || limit.Report.PerSecond != 0 {
		t.Errorf("protocol.traffic_limit = %+v, want no threshold and no enforcement", limit)
	}
}

func TestLoad_LimitsComeFromTheEnvironment(t *testing.T) {
	clearSCEUIEnv(t)
	t.Setenv("KILOCENTER_GENERAL_STATION_LIMIT_PER_COMPANY", "25")
	t.Setenv("KILOCENTER_PROTOCOL_TRAFFIC_LIMIT_ENFORCE", "true")
	t.Setenv("KILOCENTER_PROTOCOL_TRAFFIC_LIMIT_UPLINK_PER_SECOND", "50")
	t.Setenv("KILOCENTER_PROTOCOL_TRAFFIC_LIMIT_UPLINK_BURST", "200")

	cfg, err := Load(writeSCEUIConfig(t, ""))
	if err != nil {
		t.Fatalf("Load() error: %v", err)
	}
	if cfg.General.StationLimitPerCompany != 25 {
		t.Errorf("station limit = %d, want 25", cfg.General.StationLimitPerCompany)
	}
	if got := cfg.Protocol.TrafficLimit; !got.Enforce || got.Uplink.PerSecond != 50 || got.Uplink.Burst != 200 {
		t.Errorf("traffic limit = %+v, want enforce with uplink 50 per second, burst 200", got)
	}
}

func TestValidateServiceCenterConfig_ARateWithoutABurstOrANegativeRateIsRejected(t *testing.T) {
	clearSCEUIEnv(t)
	loaded, err := Load(writeSCEUIConfig(t, ""))
	if err != nil {
		t.Fatalf("Load() error: %v", err)
	}
	if err := ValidateServiceCenterConfig(&loaded.Protocol); err != nil {
		t.Fatalf("the defaults must validate: %v", err)
	}
	for name, rate := range map[string]FrameRateConfig{
		"rate without burst": {PerSecond: 5},
		"negative burst":     {PerSecond: 0, Burst: -1},
		"negative rate":      {PerSecond: -1, Burst: 1},
	} {
		t.Run(name, func(t *testing.T) {
			cfg := loaded.Protocol
			cfg.TrafficLimit.Attach = rate
			if err := ValidateServiceCenterConfig(&cfg); err == nil {
				t.Fatal("the invalid rate was accepted")
			}
		})
	}
	cfg := loaded.Protocol
	cfg.TrafficLimit.Attach = FrameRateConfig{PerSecond: 5, Burst: 10}
	if err := ValidateServiceCenterConfig(&cfg); err != nil {
		t.Fatalf("a rate with a burst was refused: %v", err)
	}
}

func TestLoad_ANegativeStationLimitIsRejected(t *testing.T) {
	clearSCEUIEnv(t)
	t.Setenv("KILOCENTER_GENERAL_STATION_LIMIT_PER_COMPANY", "-3")
	if _, err := Load(writeSCEUIConfig(t, "")); err == nil {
		t.Fatal("Load() accepted a negative station limit")
	}
}
