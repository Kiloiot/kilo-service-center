package grpcservices

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

// readingOpenUntil answers that a reading is open until the moment given.
type readingOpenUntil struct {
	until time.Time
	err   error
}

// decidedInTime is a wait that ends with the decision of the open reading.
const decidedInTime = 300 * time.Millisecond

func (r readingOpenUntil) HasOpenReading(context.Context, int64, []byte) (bool, error) {
	return time.Now().Before(r.until), r.err
}

func TestReadingAwareStore_ChangesWaitForTheOpenReading(t *testing.T) {
	eui := testEUI(0x21)
	changes := map[string]func(context.Context, EndpointStore) error{
		"update": func(ctx context.Context, s EndpointStore) error { return s.Update(ctx, &models.EndPoint{EUI: eui}) },
		"update the EUI": func(ctx context.Context, s EndpointStore) error {
			_, err := s.UpdateWithEUI(ctx, 1, eui[:], &models.EndPoint{EUI: eui})
			return err
		},
		"remove": func(ctx context.Context, s EndpointStore) error {
			_, err := s.DeleteByTenant(ctx, 1, eui[:])
			return err
		},
	}
	waits := map[string]struct{ open, want time.Duration }{
		"nothing open":      {0, 0},
		"decided in time":   {decidedInTime, decidedInTime},
		"cannot be decided": {time.Hour, openReadingLimit},
	}
	for change, apply := range changes {
		for name, wait := range waits {
			t.Run(change+"/"+name, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					started := time.Now()
					store := NewReadingAwareStore(&endpointStoreStub{}, readingOpenUntil{until: started.Add(wait.open)})
					require.NoError(t, apply(t.Context(), store))
					assert.Equal(t, wait.want, time.Since(started))
				})
			})
		}
	}
}

func TestReadingAwareStore_AFailedReadChangesNothing(t *testing.T) {
	eui := testEUI(0x21)
	store := NewReadingAwareStore(&endpointStoreStub{removedID: deletedTestEndpointID}, readingOpenUntil{err: errUpdateFailed})
	removed, err := store.DeleteByTenant(t.Context(), 1, eui[:])
	require.ErrorIs(t, err, errUpdateFailed)
	assert.Zero(t, removed)
}
