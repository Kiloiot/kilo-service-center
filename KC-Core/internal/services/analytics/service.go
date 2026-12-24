// Package analytics provides data analytics and aggregation services.
package analytics

import (
	"context"
	"fmt"
	"time"

	"github.com/Kiloiot/kilo-service-center/KC-Core/internal/services/grpcservices"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/logger"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/stationview"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/mioty"
	"github.com/Kiloiot/kilo-service-center/pkg/clock"
)

// MessageStore provides message analytics queries.
type MessageStore interface {
	GetAnalyticsOverview(ctx context.Context, tenantID int64, startTime, endTime time.Time) (*Stats, error)
	GetDailyActivity(ctx context.Context, tenantID int64, startTime, endTime time.Time) ([]DailyActivity, error)
	GetSignalQualityStats(ctx context.Context, tenantID int64, startTime, endTime time.Time) (*SignalStats, error)
	GetSignalQualityByBaseStation(ctx context.Context, tenantID int64, startTime, endTime time.Time) ([]BaseStationSignalStats, error)
}

// StationSight resolves which base stations a caller may know.
type StationSight interface {
	Sight(ctx context.Context, viewer stationview.Viewer, euis ...uint64) (stationview.Sight, error)
}

// Stats represents analytics overview statistics.
type Stats struct {
	TotalMessages   int64
	ActiveEndpoints int64
	// BaseStations are the stations that were primary receivers in the window.
	BaseStations []uint64
	AvgRSSI      *float64
	AvgSNR       *float64
	FirstMessage *time.Time
	LastMessage  *time.Time
}

// DailyActivity represents daily message activity.
type DailyActivity struct {
	Day             time.Time
	MessageCount    int64
	UniqueEndpoints int64
}

// SignalStats represents signal quality statistics.
type SignalStats struct {
	AvgRSSI       float64
	MinRSSI       float64
	MaxRSSI       float64
	MedianRSSI    float64
	AvgSNR        float64
	MinSNR        float64
	MaxSNR        float64
	MedianSNR     float64
	TotalMessages int64
}

// BaseStationSignalStats is the signal quality one base station received.
type BaseStationSignalStats struct {
	BsEui        uint64
	AvgRSSI      float64
	AvgSNR       float64
	MessageCount int64
}

// Service implements grpcservices.AnalyticsService.
type Service struct {
	messageStore MessageStore
	stations     StationSight
	logger       logger.Logger
	clock        clock.Clock
}

// New creates a new analytics service; clk ends an open window, and
// stations leaves out of every figure the base stations the caller may not
// know.
func New(messageStore MessageStore, stations StationSight, log logger.Logger, clk clock.Clock) *Service {
	return &Service{
		messageStore: messageStore,
		stations:     stations,
		logger:       log,
		clock:        clk,
	}
}

// GetOverview returns analytics overview for the given time range.
func (s *Service) GetOverview(ctx context.Context, tenantID int64, startTime, endTime *time.Time) (*grpcservices.AnalyticsOverview, error) {
	start, end := s.resolveWindow(startTime, endTime, defaultAnalyticsWindow)

	stats, err := s.messageStore.GetAnalyticsOverview(stationview.SignalScope(ctx, tenantID), tenantID, start, end)
	if err != nil {
		s.logger.ErrorContext(ctx, LogAnalyticsOverviewFailed, logger.FieldTenantID, tenantID, logger.FieldError, err)
		return nil, fmt.Errorf("%w: %w", errAnalyticsOverview, err)
	}

	sight, err := s.sight(ctx, tenantID, stats.BaseStations)
	if err != nil {
		return nil, err
	}
	overview := &grpcservices.AnalyticsOverview{
		TotalMessages:      stats.TotalMessages,
		ActiveEndpoints:    stats.ActiveEndpoints,
		ActiveBaseStations: sight.Count(stats.BaseStations),
	}

	if stats.AvgRSSI != nil {
		overview.AverageRSSI = *stats.AvgRSSI
	}
	if stats.AvgSNR != nil {
		overview.AverageSNR = *stats.AvgSNR
	}

	return overview, nil
}

// GetActivity returns the window's message activity with one slot per day.
// The totals count distinct endpoints and base stations over the whole window.
func (s *Service) GetActivity(ctx context.Context, tenantID int64, startTime, endTime *time.Time, granularity string) (*grpcservices.ActivityAnalytics, error) {
	if granularity != "" && granularity != GranularityDay {
		return nil, fmt.Errorf("%w: %s", ErrUnsupportedGranularity, granularity)
	}
	start, end := s.resolveWindow(startTime, endTime, defaultActivityWindow)

	totals, err := s.messageStore.GetAnalyticsOverview(ctx, tenantID, start, end)
	if err != nil {
		s.logger.ErrorContext(ctx, LogAnalyticsActivityTotalsFailed, logger.FieldTenantID, tenantID, logger.FieldError, err)
		return nil, fmt.Errorf("%w: %w", errActivityTotals, err)
	}

	days, err := s.messageStore.GetDailyActivity(ctx, tenantID, start, end)
	if err != nil {
		s.logger.ErrorContext(ctx, LogAnalyticsDailyActivityFailed, logger.FieldTenantID, tenantID, logger.FieldError, err)
		return nil, fmt.Errorf("%w: %w", errDailyActivity, err)
	}

	sight, err := s.sight(ctx, tenantID, totals.BaseStations)
	if err != nil {
		return nil, err
	}

	slots := make([]grpcservices.ActivitySlot, len(days))
	for i, day := range days {
		slots[i] = grpcservices.ActivitySlot{
			Slot:          day.Day,
			MessageCount:  day.MessageCount,
			EndpointCount: day.UniqueEndpoints,
		}
	}

	return &grpcservices.ActivityAnalytics{
		StartTime:          start,
		EndTime:            end,
		TotalMessages:      totals.TotalMessages,
		UniqueEndpoints:    totals.ActiveEndpoints,
		UniqueBaseStations: sight.Count(totals.BaseStations),
		Slots:              slots,
	}, nil
}

// GetSignalQuality returns signal quality analytics for the given time range.
func (s *Service) GetSignalQuality(ctx context.Context, tenantID int64, startTime, endTime *time.Time) (*grpcservices.SignalQualityAnalytics, error) {
	start, end := s.resolveWindow(startTime, endTime, defaultAnalyticsWindow)

	stats, err := s.messageStore.GetSignalQualityStats(stationview.SignalScope(ctx, tenantID), tenantID, start, end)
	if err != nil {
		s.logger.ErrorContext(ctx, LogAnalyticsSignalQualityFailed, logger.FieldTenantID, tenantID, logger.FieldError, err)
		return nil, fmt.Errorf("%w: %w", errSignalQualityStats, err)
	}

	stations, err := s.messageStore.GetSignalQualityByBaseStation(stationview.SignalScope(ctx, tenantID), tenantID, start, end)
	if err != nil {
		s.logger.ErrorContext(ctx, LogAnalyticsSignalQualityByStationFailed, logger.FieldTenantID, tenantID, logger.FieldError, err)
		return nil, fmt.Errorf("%w: %w", errSignalQualityByStation, err)
	}

	euis := make([]uint64, len(stations))
	for i, station := range stations {
		euis[i] = station.BsEui
	}
	sight, err := s.sight(ctx, tenantID, euis)
	if err != nil {
		return nil, err
	}
	byStation := make([]grpcservices.BaseStationSignalQuality, 0, len(stations))
	for _, station := range stations {
		if !sight.Shows(station.BsEui) {
			continue
		}
		byStation = append(byStation, grpcservices.BaseStationSignalQuality{
			EUI:          mioty.FormatEUI64(station.BsEui),
			AverageRSSI:  station.AvgRSSI,
			AverageSNR:   station.AvgSNR,
			MessageCount: station.MessageCount,
		})
	}

	return &grpcservices.SignalQualityAnalytics{
		StartTime:     start,
		EndTime:       end,
		AverageRSSI:   stats.AvgRSSI,
		AverageSNR:    stats.AvgSNR,
		MedianRSSI:    stats.MedianRSSI,
		MedianSNR:     stats.MedianSNR,
		RSSIRange:     [2]float64{stats.MinRSSI, stats.MaxRSSI},
		SNRRange:      [2]float64{stats.MinSNR, stats.MaxSNR},
		ByBaseStation: byStation,
	}, nil
}

// sight resolves which of the stations the caller may know.
func (s *Service) sight(ctx context.Context, tenantID int64, euis []uint64) (stationview.Sight, error) {
	sight, err := s.stations.Sight(ctx, stationview.Caller(ctx, tenantID), euis...)
	if err != nil {
		s.logger.ErrorContext(ctx, LogAnalyticsStationViewFailed, logger.FieldTenantID, tenantID, logger.FieldError, err)
		return stationview.Sight{}, fmt.Errorf("%w: %w", errStationView, err)
	}
	return sight, nil
}

// resolveWindow fills an open window bound: the end defaults to now and the
// start to the lookback before the end.
func (s *Service) resolveWindow(startTime, endTime *time.Time, lookback time.Duration) (time.Time, time.Time) {
	end := s.clock.Now()
	if endTime != nil {
		end = *endTime
	}
	start := end.Add(-lookback)
	if startTime != nil {
		start = *startTime
	}
	return start, end
}

// Ensure Service implements grpcservices.AnalyticsService
var _ grpcservices.AnalyticsService = (*Service)(nil)

// GranularityDay is the only activity bucket width the message store aggregates by.
const GranularityDay = "day"

// defaultAnalyticsWindow is the lookback for overview and signal-quality
// queries when the caller provides no explicit start time (last 24 hours).
const defaultAnalyticsWindow = 24 * time.Hour

// defaultActivityWindow is the lookback for activity queries when the caller
// provides no explicit start time (last 7 days).
const defaultActivityWindow = 7 * 24 * time.Hour
