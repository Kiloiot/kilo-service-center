package bssciservices

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/bssci"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/logger"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/testutil"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/mioty"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

type scriptedSettler struct {
	results []*models.SettledTransmission
	err     error
}

func (s *scriptedSettler) SettleNext(context.Context, models.Settlement, []models.DeliveryChannel) (*models.SettledTransmission, error) {
	if s.err != nil || len(s.results) == 0 {
		return nil, s.err
	}
	next := s.results[0]
	s.results = s.results[1:]
	return next, nil
}

func (s *scriptedSettler) DeleteDecided(context.Context) (int64, error) { return 0, nil }

func (s *scriptedSettler) MatchKeptAcknowledgments(context.Context, int) (int, error) { return 0, nil }

type recordingSink struct{ readings []bssci.DecidedReading }

func (r *recordingSink) ReadingDecided(_ context.Context, reading bssci.DecidedReading) {
	r.readings = append(r.readings, reading)
}

func TestReadingWorker_ReportsEveryDecidedReadingOnceAndStopsWhenNoneIsDue(t *testing.T) {
	settled := &models.SettledTransmission{StationSessionID: 9, Message: &mioty.ULDataMessage{ID: "r1", EpEui: 5, DlOpen: true}}
	sink := &recordingSink{}
	worker, err := NewReadingWorker(&scriptedSettler{results: []*models.SettledTransmission{settled}}, nil, nil, sink, 0, logger.NewNop())
	require.NoError(t, err)

	assert.True(t, worker.settleOne(testutil.TestContext()))
	assert.False(t, worker.settleOne(testutil.TestContext()))

	require.Len(t, worker.decided, 1)
	reading := <-worker.decided
	assert.Equal(t, "r1", reading.ReadingID)
	assert.EqualValues(t, 9, reading.StationSessionID)
	assert.True(t, reading.DlOpen)
}

func TestReadingWorker_AFullHandOverDropsTheOfferAndKeepsDeciding(t *testing.T) {
	var results []*models.SettledTransmission
	for i := 0; i < readingHandOverSize+3; i++ {
		results = append(results, &models.SettledTransmission{Message: &mioty.ULDataMessage{ID: "r"}})
	}
	worker, err := NewReadingWorker(&scriptedSettler{results: results}, nil, nil, &recordingSink{}, 0, logger.NewNop())
	require.NoError(t, err)

	for worker.settleOne(testutil.TestContext()) {
	}

	assert.Len(t, worker.decided, readingHandOverSize)
}

type batchCleaner struct {
	scriptedSettler
	batches []int64
}

func (b *batchCleaner) DeleteDecided(context.Context) (int64, error) {
	next := b.batches[0]
	b.batches = b.batches[1:]
	return next, nil
}

func TestReadingWorker_CleanupGoesOnWhileABatchIsFull(t *testing.T) {
	cleaner := &batchCleaner{batches: []int64{int64(models.DecidedCleanupBatch), int64(models.DecidedCleanupBatch), 7}}
	worker, err := NewReadingWorker(cleaner, nil, nil, &recordingSink{}, 0, logger.NewNop())
	require.NoError(t, err)

	worker.deleteDecided(testutil.TestContext())

	assert.Empty(t, cleaner.batches)
}

func TestReadingWorker_AFailedDecisionIsNotReported(t *testing.T) {
	sink := &recordingSink{}
	worker, err := NewReadingWorker(&scriptedSettler{err: errors.New("store down")}, nil, nil, sink, 0, logger.NewNop())
	require.NoError(t, err)

	assert.False(t, worker.settleOne(testutil.TestContext()))
	assert.Empty(t, sink.readings)
}

func TestReadingWorker_ASinkIsRequired(t *testing.T) {
	_, err := NewReadingWorker(&scriptedSettler{}, nil, nil, nil, 0, logger.NewNop())

	require.ErrorIs(t, err, errReadingWorkerNoSink)
}
