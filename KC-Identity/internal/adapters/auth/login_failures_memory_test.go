package auth

import (
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/testutil"
	authsvc "github.com/Kiloiot/kilo-service-center/KC-Identity/internal/services/auth"
)

const (
	testFailureWindow   = time.Minute
	testKnownFor        = time.Hour
	testFailureCapacity = 2
	testFailureLimit    = 2
	testAccountLimit    = 6
	testAccountA        = "a@example.com"
	testAccountB        = "b@example.com"
	testAccountC        = "c@example.com"
	testClientX         = "203.0.113.1"
	testClientY         = "198.51.100.2"
	testManyAccounts    = 100000
)

func storeAt(clock *time.Time, capacity int) *MemoryLoginFailureStore {
	store := NewMemoryLoginFailureStore(testFailureWindow, testKnownFor, capacity)
	store.now = func() time.Time { return *clock }
	return store
}

func TestMemoryLoginFailureStore_Contract(t *testing.T) {
	runLoginAttemptStoreContract(t, func(*testing.T) authsvc.LoginAttemptStore {
		return NewMemoryLoginFailureStore(testFailureWindow, testKnownFor, testManyAccounts)
	})
}

func TestMemoryLoginFailureStore_WindowRunsFromTheFirstAttempt(t *testing.T) {
	clock := time.Unix(0, 0)
	store := storeAt(&clock, testManyAccounts)

	for i := 0; i < testFailureLimit; i++ {
		require.True(t, reserveOn(t, store, testAccountA, testClientX))
		clock = clock.Add(testFailureWindow / 4)
	}
	require.False(t, reserveOn(t, store, testAccountA, testClientX))

	clock = clock.Add(testFailureWindow / 2)
	require.True(t, reserveOn(t, store, testAccountA, testClientX), "the window runs from the first attempt")
}

func TestMemoryLoginFailureStore_TheAccountWindowEndsToo(t *testing.T) {
	clock := time.Unix(0, 0)
	store := storeAt(&clock, testManyAccounts)
	exhaustAccount(t, store, testAccountA)
	require.False(t, reserveOn(t, store, testAccountA, testClientY))

	clock = clock.Add(testFailureWindow)
	require.True(t, reserveOn(t, store, testAccountA, testClientY))
}

func TestMemoryLoginFailureStore_AKnownClientIsForgottenAfterItsTTL(t *testing.T) {
	clock := time.Unix(0, 0)
	store := storeAt(&clock, testManyAccounts)
	ctx := testutil.TestContext()
	require.True(t, reserveOn(t, store, testAccountA, testClientX))
	require.NoError(t, store.RecordSuccess(ctx, testAccountA, testClientX))

	clock = clock.Add(testKnownFor)
	exhaustAccount(t, store, testAccountA)
	require.False(t, reserveOn(t, store, testAccountA, testClientX))
}

func TestMemoryLoginFailureStore_ExpiredClientsArePruned(t *testing.T) {
	clock := time.Unix(0, 0)
	store := storeAt(&clock, testManyAccounts)
	for i := 0; i < testAccountLimit; i++ {
		require.True(t, reserveOn(t, store, testAccountA, distinctClient(i)))
	}

	clock = clock.Add(testFailureWindow)
	require.True(t, reserveOn(t, store, testAccountA, testClientX))
	require.Len(t, store.byAccount[testAccountA].Value.(*accountAttempts).clients, 1,
		"clients whose window ended are dropped")
}

func TestMemoryLoginFailureStore_StaysWithinCapacityByDroppingTheLeastRecentlyUsed(t *testing.T) {
	clock := time.Unix(0, 0)
	store := storeAt(&clock, testFailureCapacity)

	for _, account := range []string{testAccountA, testAccountB} {
		for i := 0; i < testFailureLimit; i++ {
			require.True(t, reserveOn(t, store, account, testClientX))
		}
	}
	require.True(t, reserveOn(t, store, testAccountC, testClientX))

	require.Equal(t, testFailureCapacity, store.len())
	require.False(t, reserveOn(t, store, testAccountB, testClientX), "the more recently used account is kept")
	require.True(t, reserveOn(t, store, testAccountA, testClientX), "the least recently used account made room")
}

func BenchmarkMemoryLoginFailureStore_NewAccountWhenFull(b *testing.B) {
	ctx := testutil.TestContext()
	store := NewMemoryLoginFailureStore(testFailureWindow, testKnownFor, testManyAccounts)
	for i := 0; i < testManyAccounts; i++ {
		_, _ = store.ReserveAttempt(ctx, strconv.Itoa(i), testClientX, testLimits)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = store.ReserveAttempt(ctx, testAccountC+strconv.Itoa(i), testClientX, testLimits)
	}
}

func (s *MemoryLoginFailureStore) len() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.byUse.Len()
}
