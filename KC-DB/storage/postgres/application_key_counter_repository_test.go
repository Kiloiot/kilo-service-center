package postgres

import (
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Kiloiot/kilo-service-center/KC-DB/storage"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
	"github.com/Kiloiot/kilo-service-center/pkg/testutil"
)

func keyFingerprint(last byte) models.KeyFingerprint {
	return append(make([]byte, 31), last)
}

func newKeyCounterRepo(t *testing.T) (*ApplicationKeyCounterRepository, *activationFixture) {
	f := newActivationFixture(t)
	return NewApplicationKeyCounterRepository(f.db), f
}

func TestKeyCounter_NumbersStartAtZeroAndRiseByOne(t *testing.T) {
	repo, _ := newKeyCounterRepo(t)
	ctx := testutil.TestContext()
	for want := uint32(0); want < 3; want++ {
		got, status, err := repo.Reserve(ctx, keyFingerprint(1), models.CounterDownlink)
		require.NoError(t, err)
		assert.Equal(t, want, got)
		assert.Equal(t, models.KeyCounterOpen, status)
	}
}

func TestKeyCounter_ConcurrentReservationsNeverShareANumber(t *testing.T) {
	repo, _ := newKeyCounterRepo(t)
	const workers = 24
	numbers := make(chan uint32, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got, _, err := repo.Reserve(testutil.TestContext(), keyFingerprint(2), models.CounterDownlink)
			assert.NoError(t, err)
			numbers <- got
		}()
	}
	wg.Wait()
	close(numbers)
	seen := map[uint32]bool{}
	for n := range numbers {
		assert.False(t, seen[n], "number %d given out twice", n)
		seen[n] = true
	}
	assert.Len(t, seen, workers)
}

func TestKeyCounter_ARolledBackTransactionSpendsNoNumber(t *testing.T) {
	_, f := newKeyCounterRepo(t)
	ctx := testutil.TestContext()
	tx, err := f.db.BeginTxx(ctx, nil)
	require.NoError(t, err)
	got, _, err := NewApplicationKeyCounterRepository(tx).Reserve(ctx, keyFingerprint(3), models.CounterDownlink)
	require.NoError(t, err)
	assert.Zero(t, got)
	require.NoError(t, tx.Rollback())

	got, _, err = NewApplicationKeyCounterRepository(f.db).Reserve(ctx, keyFingerprint(3), models.CounterDownlink)
	require.NoError(t, err)
	assert.Zero(t, got, "the number was not consumed")
}

func TestKeyCounter_TheLastNumberClosesTheCounterAndItNeverWraps(t *testing.T) {
	repo, f := newKeyCounterRepo(t)
	ctx := testutil.TestContext()
	fp := keyFingerprint(4)
	require.NoError(t, repo.MarkUnproven(ctx, fp, models.CounterDownlink))
	require.NoError(t, repo.Prove(ctx, fp, models.CounterDownlink, models.MaxApplicationCounter-1))

	got, status, err := repo.Reserve(ctx, fp, models.CounterDownlink)
	require.NoError(t, err)
	assert.Equal(t, uint32(models.MaxApplicationCounter), got)
	assert.Equal(t, models.KeyCounterExhausted, status)

	_, _, err = repo.Reserve(ctx, fp, models.CounterDownlink)
	assert.ErrorIs(t, err, storage.ErrCounterExhausted)
	assert.ErrorIs(t, repo.Prove(ctx, fp, models.CounterDownlink, 5), storage.ErrCounterBelowLast)

	require.NoError(t, repo.RequireNewKey(ctx, activationTestTenant, f.endpoint.ID))
}

func TestKeyCounter_UnprovenBlocksUntilProvenAndNeverGoesBack(t *testing.T) {
	repo, _ := newKeyCounterRepo(t)
	ctx := testutil.TestContext()
	fp := keyFingerprint(5)
	for i := 0; i < 3; i++ {
		_, _, err := repo.Reserve(ctx, fp, models.CounterDownlink)
		require.NoError(t, err)
	}
	require.NoError(t, repo.MarkUnproven(ctx, fp, models.CounterDownlink))
	_, _, err := repo.Reserve(ctx, fp, models.CounterDownlink)
	assert.ErrorIs(t, err, storage.ErrCounterUnproven)

	assert.ErrorIs(t, repo.Prove(ctx, fp, models.CounterDownlink, 1), storage.ErrCounterBelowLast, "last used was 2")
	require.NoError(t, repo.Prove(ctx, fp, models.CounterDownlink, 10))
	got, _, err := repo.Reserve(ctx, fp, models.CounterDownlink)
	require.NoError(t, err)
	assert.Equal(t, uint32(11), got)
}

func TestKeyCounter_SurvivesTheEndpointAndItsJoin(t *testing.T) {
	repo, f := newKeyCounterRepo(t)
	ctx := testutil.TestContext()
	fp := keyFingerprint(6)
	_, _, err := repo.Reserve(ctx, fp, models.CounterDownlink)
	require.NoError(t, err)

	_, err = f.db.ExecContext(ctx, `DELETE FROM endpoints WHERE tenant_id = $1 AND id = $2`, activationTestTenant, f.endpoint.ID)
	require.NoError(t, err)

	got, _, err := repo.Reserve(ctx, fp, models.CounterDownlink)
	require.NoError(t, err)
	assert.Equal(t, uint32(1), got, "the same key continues where it stopped")
}

func TestProve_AKeyWithoutACounterStartsAtTheProvenNumber(t *testing.T) {
	repo, _ := newKeyCounterRepo(t)
	ctx := testutil.TestContext()
	fp := keyFingerprint(44)

	require.NoError(t, repo.Prove(ctx, fp, models.CounterDownlink, 12))

	number, _, err := repo.Reserve(ctx, fp, models.CounterDownlink)
	require.NoError(t, err)
	assert.Equal(t, uint32(13), number)
}
