package statistics

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Kiloiot/kilo-service-center/KC-Core/internal/testsupport/stationtest"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/authz"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/logger"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/testutil"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/mioty"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

const (
	stationCount              = 1
	statsTenant        int64  = 41
	statsOwnStation    uint64 = 0x70B3D59CD0004101
	statsOtherStation  uint64 = 0x70B3D59CD0004201
	statsOwnMessages   int64  = 3
	statsOtherMessages int64  = 8
)

type fakeEndpoints struct{}

func (fakeEndpoints) CountByTenant(context.Context, int64) (int64, error) { return 1, nil }

type fakeStations struct{}

func (fakeStations) GetStatistics(context.Context, int64) (*models.BaseStationStatistics, error) {
	return &models.BaseStationStatistics{TotalCount: stationCount}, nil
}

// sharedRadioMessages counts uplinks of which another tenant's station was
// the primary receiver.
type sharedRadioMessages struct{}

func (sharedRadioMessages) GetOverallStats(context.Context, int64) (*mioty.MessageStats, error) {
	return &mioty.MessageStats{TotalCount: statsOwnMessages + statsOtherMessages}, nil
}

func (sharedRadioMessages) GetHourlyActivity(context.Context, int64, time.Time, time.Time) ([]mioty.HourlyActivity, error) {
	return nil, nil
}

func (sharedRadioMessages) GetDailyActivity(context.Context, int64, time.Time, time.Time) ([]mioty.DailyActivity, error) {
	return nil, nil
}

func (sharedRadioMessages) GetWeeklyActivity(context.Context, int64, time.Time, time.Time) ([]mioty.WeeklyActivity, error) {
	return nil, nil
}

func (sharedRadioMessages) GetMonthlyActivity(context.Context, int64, time.Time, time.Time) ([]mioty.MonthlyActivity, error) {
	return nil, nil
}

func (sharedRadioMessages) GetMessageCountsByEndpoint(context.Context, int64, time.Time, time.Time) (map[string]int64, error) {
	return map[string]int64{}, nil
}

func (sharedRadioMessages) GetMessageCountsByBaseStation(context.Context, int64, time.Time, time.Time) (map[uint64]int64, error) {
	return map[uint64]int64{statsOwnStation: statsOwnMessages, statsOtherStation: statsOtherMessages}, nil
}

func newStatisticsService() *Service {
	owners := stationtest.Owners{statsTenant: {statsOwnStation}}
	return New(fakeEndpoints{}, fakeStations{}, sharedRadioMessages{}, stationtest.Directory(owners), logger.NewNop())
}

func TestGetStatistics_CountsOnlyTheTenantsOwnStations(t *testing.T) {
	result, err := newStatisticsService().GetStatistics(testutil.TestContext(), statsTenant, nil, nil, "")

	require.NoError(t, err)
	assert.Equal(t, map[string]int64{mioty.FormatEUI64(statsOwnStation): statsOwnMessages}, result.BaseStationMessageCounts)
	assert.Equal(t, statsOwnMessages+statsOtherMessages, result.TotalMessages, "the tenant's uplinks still count")
}

func TestGetStatistics_AnAdministratorSeesEveryStation(t *testing.T) {
	ctx := authz.WithRoles(testutil.TestContext(), authz.AllRoles)

	result, err := newStatisticsService().GetStatistics(ctx, statsTenant, nil, nil, "")

	require.NoError(t, err)
	assert.Equal(t, map[string]int64{
		mioty.FormatEUI64(statsOwnStation):   statsOwnMessages,
		mioty.FormatEUI64(statsOtherStation): statsOtherMessages,
	}, result.BaseStationMessageCounts)
}
