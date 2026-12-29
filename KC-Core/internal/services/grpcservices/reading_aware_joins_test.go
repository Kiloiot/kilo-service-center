package grpcservices

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/bssci"
)

type readingOpenUntilByID struct{ until time.Time }

func (r readingOpenUntilByID) HasOpenReadingOfEndpoint(context.Context, int64, int64) (bool, error) {
	return time.Now().Before(r.until), nil
}

type joinsStub struct {
	bssci.JoinReservations
	completedAfter time.Duration
	started        time.Time
	calls          int
}

func (j *joinsStub) CompleteJoin(context.Context, bssci.JoinCompletion) (bool, error) {
	j.calls++
	j.completedAfter = time.Since(j.started)
	return true, nil
}

const (
	decidedAfter = 300 * time.Millisecond
	contextEnds  = 100 * time.Millisecond
)

func TestReadingAwareJoins_TheConfirmationWaitsForTheOpenReadingThenGoesAhead(t *testing.T) {
	waits := map[string]struct{ open, want time.Duration }{
		"nothing open":      {0, 0},
		"decided in time":   {decidedAfter, decidedAfter},
		"cannot be decided": {time.Hour, openReadingLimit},
	}
	for name, wait := range waits {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				joins := &joinsStub{started: time.Now()}
				wrapped := NewReadingAwareJoins(joins, readingOpenUntilByID{until: time.Now().Add(wait.open)})

				done, err := wrapped.CompleteJoin(t.Context(), bssci.JoinCompletion{TenantID: 1, EndpointID: 2})

				require.NoError(t, err)
				assert.True(t, done)
				assert.Equal(t, 1, joins.calls)
				assert.Equal(t, wait.want, joins.completedAfter)
			})
		})
	}
}

func TestReadingAwareJoins_AnEndedWaitWritesNothingWhenTheContextEnds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		joins := &joinsStub{started: time.Now()}
		wrapped := NewReadingAwareJoins(joins, readingOpenUntilByID{until: time.Now().Add(time.Hour)})
		ctx, cancel := context.WithTimeout(t.Context(), contextEnds)
		defer cancel()

		done, err := wrapped.CompleteJoin(ctx, bssci.JoinCompletion{})

		require.Error(t, err)
		assert.False(t, done)
		assert.Zero(t, joins.calls)
	})
}
