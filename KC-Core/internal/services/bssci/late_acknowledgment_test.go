package bssciservices

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/logger"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/testutil"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/mioty"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

type resultWriterDouble struct {
	DownlinkOutcomeWriter
	err error
}

func (w resultWriterDouble) UpdateDownlinkResult(context.Context, int64, uint64, *mioty.DLDataResult) (*storage.DownlinkMessage, error) {
	return &storage.DownlinkMessage{}, w.err
}

type keptDouble struct {
	asked []int64
	found *models.DownlinkAcknowledged
	err   error
}

func (k *keptDouble) AcknowledgePending(_ context.Context, _ int64, _ uint64, window int64) (*models.DownlinkAcknowledged, error) {
	k.asked = append(k.asked, window)
	return k.found, k.err
}

func sentResult(window uint32) *mioty.DLDataResult {
	return &mioty.DLDataResult{Result: mioty.DLDataResultSent, PacketCnt: &window}
}

func TestLateAcknowledging_ASentResultCompletesTheKeptAcknowledgment(t *testing.T) {
	kept := &keptDouble{found: &models.DownlinkAcknowledged{QueID: 5}}
	late, err := NewLateAcknowledging(resultWriterDouble{}, kept, logger.NewNop())
	require.NoError(t, err)

	downlink, err := late.UpdateDownlinkResult(testutil.TestContext(), 1, 2, sentResult(11))

	require.NoError(t, err)
	assert.NotNil(t, downlink)
	assert.Equal(t, []int64{11}, kept.asked)
}

func TestLateAcknowledging_OtherResultsAndRefusedResultsMatchNothing(t *testing.T) {
	expired := &mioty.DLDataResult{Result: mioty.DLDataResultExpired}
	for name, c := range map[string]struct {
		writer resultWriterDouble
		result *mioty.DLDataResult
	}{
		"a result that is not sent":       {resultWriterDouble{}, expired},
		"a sent result without a counter": {resultWriterDouble{}, &mioty.DLDataResult{Result: mioty.DLDataResultSent}},
		"a result the store refused":      {resultWriterDouble{err: storage.ErrDownlinkFinished}, sentResult(3)},
	} {
		t.Run(name, func(t *testing.T) {
			kept := &keptDouble{}
			late, err := NewLateAcknowledging(c.writer, kept, logger.NewNop())
			require.NoError(t, err)

			_, _ = late.UpdateDownlinkResult(testutil.TestContext(), 1, 2, c.result)

			assert.Empty(t, kept.asked)
		})
	}
}

func TestLateAcknowledging_AFailedMatchNeverFailsTheStationsResult(t *testing.T) {
	kept := &keptDouble{err: errors.New("database gone")}
	late, err := NewLateAcknowledging(resultWriterDouble{}, kept, logger.NewNop())
	require.NoError(t, err)

	downlink, err := late.UpdateDownlinkResult(testutil.TestContext(), 1, 2, sentResult(3))

	require.NoError(t, err)
	assert.NotNil(t, downlink)
}

func TestNewLateAcknowledging_RefusesMissingCollaborators(t *testing.T) {
	_, err := NewLateAcknowledging(nil, &keptDouble{}, logger.NewNop())
	assert.ErrorIs(t, err, ErrNilDownlinkWriter)
	_, err = NewLateAcknowledging(resultWriterDouble{}, nil, logger.NewNop())
	assert.ErrorIs(t, err, errNilKeptAcknowledgments)
	_, err = NewLateAcknowledging(resultWriterDouble{}, &keptDouble{}, nil)
	assert.ErrorIs(t, err, ErrNilDownlinkServiceLogger)
}
