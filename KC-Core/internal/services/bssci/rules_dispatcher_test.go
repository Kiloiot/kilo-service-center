package bssciservices

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/bssci"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/testutil"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

type countingDispatcher struct{ dispatched, queued int }

func (c *countingDispatcher) DispatchIfAvailable(context.Context, int64, *bssci.Session, uint64, string, bool) (bool, error) {
	c.dispatched++
	return true, nil
}

func (c *countingDispatcher) DispatchQueue(context.Context, int64, uuid.UUID, *bssci.Session, uint64, uint64) (bool, error) {
	c.queued++
	return true, nil
}

type fakeRules struct {
	status models.RulesStatus
	err    error
}

func (f fakeRules) RulesStatus(context.Context, int64, []byte) (models.RulesStatus, error) {
	return f.status, f.err
}

type fakeHolds struct{ held, released []models.HoldReason }

func (f *fakeHolds) Hold(_ context.Context, _ int64, _ []byte, reason models.HoldReason) error {
	f.held = append(f.held, reason)
	return nil
}

func (f *fakeHolds) Release(_ context.Context, _ int64, _ []byte, reason models.HoldReason) error {
	f.released = append(f.released, reason)
	return nil
}

func newRulesDispatcherForTest(t *testing.T, rules fakeRules) (bssci.DownlinkDispatcher, *countingDispatcher, *countingDispatcher, *fakeHolds) {
	previous, active, holds := &countingDispatcher{}, &countingDispatcher{}, &fakeHolds{}
	d, err := NewRulesDispatcher(&mockLoggerForDispatch{}, models.ByRules[bssci.DownlinkDispatcher]{Previous: previous, Active: active}, rules, holds)
	require.NoError(t, err)
	return d, previous, active, holds
}

func TestRulesDispatcher_EachEndpointFollowsItsOwnRules(t *testing.T) {
	ctx := testutil.TestContext()
	d, previous, active, holds := newRulesDispatcherForTest(t, fakeRules{status: models.RulesPrevious})
	ok, err := d.DispatchIfAvailable(ctx, 1, &bssci.Session{}, 7, "m", false)
	require.NoError(t, err)
	assert.True(t, ok)
	assert.Equal(t, 1, previous.dispatched)
	assert.Zero(t, active.dispatched)
	assert.Empty(t, holds.held)

	d, previous, active, _ = newRulesDispatcherForTest(t, fakeRules{status: models.RulesActive})
	_, err = d.DispatchQueue(ctx, 1, uuid.New(), &bssci.Session{}, 5, 7)
	require.NoError(t, err)
	assert.Equal(t, 1, active.queued)
	assert.Zero(t, previous.queued)
}

func TestRulesDispatcher_ADrainingEndpointSendsNothingAndSaysWhy(t *testing.T) {
	d, previous, active, holds := newRulesDispatcherForTest(t, fakeRules{status: models.RulesDraining})
	ok, err := d.DispatchIfAvailable(testutil.TestContext(), 1, &bssci.Session{}, 7, "m", false)
	require.NoError(t, err)
	assert.False(t, ok)
	ok, err = d.DispatchQueue(testutil.TestContext(), 1, uuid.New(), &bssci.Session{}, 5, 7)
	require.NoError(t, err)
	assert.False(t, ok)
	assert.Zero(t, previous.dispatched+previous.queued+active.dispatched+active.queued)
	assert.Equal(t, []models.HoldReason{models.HoldDraining, models.HoldDraining}, holds.held)
}

func TestRulesDispatcher_AnEndpointThatLeavesDrainingStopsWaiting(t *testing.T) {
	d, _, _, holds := newRulesDispatcherForTest(t, fakeRules{status: models.RulesActive})
	_, err := d.DispatchIfAvailable(testutil.TestContext(), 1, &bssci.Session{}, 7, "m", false)
	require.NoError(t, err)
	assert.Equal(t, []models.HoldReason{models.HoldDraining}, holds.released)
}

func TestRulesDispatcher_UnreadRulesSendNothing(t *testing.T) {
	d, previous, active, _ := newRulesDispatcherForTest(t, fakeRules{err: errors.New("db down")})
	ok, err := d.DispatchIfAvailable(testutil.TestContext(), 1, &bssci.Session{}, 7, "m", false)
	require.Error(t, err)
	assert.False(t, ok)
	assert.Zero(t, previous.dispatched+active.dispatched)
}

func TestNewRulesDispatcher_RefusesMissingParts(t *testing.T) {
	both := models.ByRules[bssci.DownlinkDispatcher]{Previous: &countingDispatcher{}, Active: &countingDispatcher{}}
	_, err := NewRulesDispatcher(&mockLoggerForDispatch{}, models.ByRules[bssci.DownlinkDispatcher]{Previous: &countingDispatcher{}}, fakeRules{}, &fakeHolds{})
	assert.ErrorIs(t, err, ErrNilDispatcherByRules)
	_, err = NewRulesDispatcher(&mockLoggerForDispatch{}, both, nil, &fakeHolds{})
	assert.ErrorIs(t, err, ErrNilRulesLookup)
	_, err = NewRulesDispatcher(&mockLoggerForDispatch{}, both, fakeRules{}, nil)
	assert.ErrorIs(t, err, ErrNilDownlinkHolds)
	_, err = NewRulesDispatcher(nil, both, fakeRules{}, &fakeHolds{})
	assert.ErrorIs(t, err, ErrNilDispatcherLogger)
}
