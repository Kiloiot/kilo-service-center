package attemptrecovery

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/logger"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/testutil"
)

type recordingBurner struct {
	before  []time.Time
	settled int
}

func (r *recordingBurner) SettleAttempts(context.Context, time.Time) (int64, error) {
	r.settled++
	return 0, nil
}

func (r *recordingBurner) BurnStalePrepared(_ context.Context, before time.Time) (int64, error) {
	r.before = append(r.before, before)
	return 1, nil
}

func TestSweepOnce_BurnsOnlyAttemptsOlderThanTheGracePeriod(t *testing.T) {
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	burner := &recordingBurner{}
	worker, err := NewWorker(burner, logger.Get(), func() time.Time { return now })
	require.NoError(t, err)

	worker.SweepOnce(testutil.TestContext())

	require.Len(t, burner.before, 1)
	assert.Equal(t, now.Add(-gracePeriod), burner.before[0])
	assert.Equal(t, 1, burner.settled)
}

func TestNewWorker_RefusesAMissingBurner(t *testing.T) {
	_, err := NewWorker(nil, logger.Get(), time.Now)
	assert.ErrorIs(t, err, errMissingDependency)
}
