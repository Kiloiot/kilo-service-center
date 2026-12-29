package messages

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Kiloiot/kilo-service-center/KC-Core/internal/adapters/streamwake"
	"github.com/Kiloiot/kilo-service-center/KC-Core/internal/services/grpcservices"
	"github.com/Kiloiot/kilo-service-center/KC-Core/internal/testsupport/stationtest"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/authz"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/logger"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/testutil"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/mioty"
)

// filterRecorder keeps the filter of the last read.
type filterRecorder struct {
	MessageStore
	mu   sync.Mutex
	last *grpcservices.MessageFilters
}

func (r *filterRecorder) record(filter *grpcservices.MessageFilters) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.last = filter
}

func (r *filterRecorder) filter() *grpcservices.MessageFilters {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.last
}

func (r *filterRecorder) List(_ context.Context, _ int64, filter *grpcservices.MessageFilters, _, _ int) ([]*mioty.ULDataMessage, int64, error) {
	r.record(filter)
	return nil, 0, nil
}

func (r *filterRecorder) ListByBaseStation(_ context.Context, _ int64, _ []byte, filter *grpcservices.MessageFilters, _, _ int) ([]*mioty.ULDataMessage, int64, error) {
	r.record(filter)
	return nil, 0, nil
}

func (r *filterRecorder) ListStored(_ context.Context, _ int64, _ []byte, filter *grpcservices.MessageFilters, _ *time.Time, _, _ int) ([]*mioty.ULDataMessage, error) {
	r.record(filter)
	return nil, nil
}

func duplicateAsked(ctx context.Context, t *testing.T, read func(context.Context, *Service, *grpcservices.MessageFilters) error) *grpcservices.MessageFilters {
	t.Helper()
	store := &filterRecorder{}
	owners := stationtest.Owners{testTenant: {mioty.EUI64FromBytes(testStationEUI)}}
	svc := New(store, nil, stationtest.Directory(owners), testPollInterval, testOverlap, streamwake.NewSignal(), testBatchSize, logger.NewNop())
	yes := true
	require.NoError(t, read(ctx, svc, &grpcservices.MessageFilters{Duplicate: &yes}))
	require.Eventually(t, func() bool { return store.filter() != nil }, time.Second, time.Millisecond)
	return store.filter()
}

var duplicateReads = map[string]func(context.Context, *Service, *grpcservices.MessageFilters) error{
	"tenant listing": func(ctx context.Context, s *Service, f *grpcservices.MessageFilters) error {
		_, _, err := s.ListMessages(ctx, testTenant, f, 10, 0)
		return err
	},
	"station listing": func(ctx context.Context, s *Service, f *grpcservices.MessageFilters) error {
		_, _, err := s.ListBaseStationMessages(ctx, testTenant, testStationEUI, f, 10, 0)
		return err
	},
	"station export": func(ctx context.Context, s *Service, f *grpcservices.MessageFilters) error {
		_, err := s.ExportBaseStationMessages(ctx, testTenant, testStationEUI, f, "json")
		return err
	},
	"tenant stream": func(ctx context.Context, s *Service, f *grpcservices.MessageFilters) error {
		ctx, cancel := context.WithCancel(ctx)
		defer cancel()
		_, err := s.StreamMessages(ctx, testTenant, f)
		return err
	},
}

func TestDuplicateFilter_ATenantAsksAboutWhatItSees(t *testing.T) {
	for name, read := range duplicateReads {
		t.Run(name, func(t *testing.T) {
			filter := duplicateAsked(testutil.TestContext(), t, read)

			require.NotNil(t, filter.DuplicateSeenBy)
			assert.Equal(t, int64(testTenant), *filter.DuplicateSeenBy)
		})
	}
}

func TestDuplicateFilter_AnAdministratorAsksTheStoredFlag(t *testing.T) {
	ctx := authz.WithRoles(testutil.TestContext(), authz.AllRoles)
	for name, read := range duplicateReads {
		t.Run(name, func(t *testing.T) {
			filter := duplicateAsked(ctx, t, read)

			assert.Nil(t, filter.DuplicateSeenBy)
		})
	}
}
