package auth

import (
	"strconv"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/testutil"
	authsvc "github.com/Kiloiot/kilo-service-center/KC-Identity/internal/services/auth"
)

const testParallelAttempts = 50

var testLimits = authsvc.LoginLimits{PerClient: testFailureLimit, PerAccount: testAccountLimit}

func reserveOn(t *testing.T, store authsvc.LoginAttemptStore, account, client string) bool {
	t.Helper()
	allowed, err := store.ReserveAttempt(testutil.TestContext(), account, client, testLimits)
	require.NoError(t, err)
	return allowed
}

func distinctClient(i int) string {
	return "2001:db8:" + strconv.Itoa(i) + "::/64"
}

// exhaustAccount spends the account-wide limit from distinct clients, none
// reaching its own limit.
func exhaustAccount(t *testing.T, store authsvc.LoginAttemptStore, account string) {
	t.Helper()
	for i := 0; i < testAccountLimit; i++ {
		require.True(t, reserveOn(t, store, account, distinctClient(i)))
	}
}

// runLoginAttemptStoreContract is the behavior every LoginAttemptStore shares.
func runLoginAttemptStoreContract(t *testing.T, newStore func(t *testing.T) authsvc.LoginAttemptStore) {
	ctx := testutil.TestContext()

	t.Run("each client of an account is limited apart", func(t *testing.T) {
		store := newStore(t)
		for i := 0; i < testFailureLimit; i++ {
			require.True(t, reserveOn(t, store, testAccountA, testClientX))
		}
		require.False(t, reserveOn(t, store, testAccountA, testClientX))
		require.True(t, reserveOn(t, store, testAccountA, testClientY), "another client of the account is not locked")
		require.True(t, reserveOn(t, store, testAccountB, testClientX), "another account is not locked")
	})

	t.Run("guesses spread over many clients reach the account-wide limit", func(t *testing.T) {
		store := newStore(t)
		exhaustAccount(t, store, testAccountA)
		require.False(t, reserveOn(t, store, testAccountA, distinctClient(testAccountLimit)),
			"a new client is refused once the account as a whole reached its limit")
		require.True(t, reserveOn(t, store, testAccountB, testClientX), "another account is not throttled")
	})

	t.Run("the owner signs in from a known client while the account is under attack", func(t *testing.T) {
		store := newStore(t)
		require.True(t, reserveOn(t, store, testAccountA, testClientX))
		require.NoError(t, store.RecordSuccess(ctx, testAccountA, testClientX))
		exhaustAccount(t, store, testAccountA)

		require.True(t, reserveOn(t, store, testAccountA, testClientX), "a client that signed in passes the account-wide limit")
		require.False(t, reserveOn(t, store, testAccountA, testClientY), "an unknown client does not")
	})

	t.Run("a known client is still held to its own limit", func(t *testing.T) {
		store := newStore(t)
		require.True(t, reserveOn(t, store, testAccountA, testClientX))
		require.NoError(t, store.RecordSuccess(ctx, testAccountA, testClientX))
		for i := 0; i < testFailureLimit; i++ {
			require.True(t, reserveOn(t, store, testAccountA, testClientX))
		}
		require.False(t, reserveOn(t, store, testAccountA, testClientX))
	})

	t.Run("a success clears only the client that signed in", func(t *testing.T) {
		store := newStore(t)
		for i := 0; i < testFailureLimit; i++ {
			require.True(t, reserveOn(t, store, testAccountA, testClientY))
		}
		require.True(t, reserveOn(t, store, testAccountA, testClientX))
		require.NoError(t, store.RecordSuccess(ctx, testAccountA, testClientX))

		require.False(t, reserveOn(t, store, testAccountA, testClientY), "the guessing client stays locked")
		for i := 0; i < testFailureLimit; i++ {
			require.True(t, reserveOn(t, store, testAccountA, testClientX), "the signed-in client starts over")
		}
	})

	t.Run("a success does not count against the account", func(t *testing.T) {
		store := newStore(t)
		for i := 0; i < testAccountLimit; i++ {
			require.True(t, reserveOn(t, store, testAccountA, testClientX))
			require.NoError(t, store.RecordSuccess(ctx, testAccountA, testClientX))
		}
		require.True(t, reserveOn(t, store, testAccountA, testClientY), "sign-ins are not failures")
	})

	t.Run("a released attempt is uncounted from the client and the account", func(t *testing.T) {
		store := newStore(t)
		for i := 0; i < testFailureLimit; i++ {
			require.True(t, reserveOn(t, store, testAccountA, testClientX))
		}
		require.NoError(t, store.ReleaseAttempt(ctx, testAccountA, testClientX))
		require.True(t, reserveOn(t, store, testAccountA, testClientX))

		other := newStore(t)
		exhaustAccount(t, other, testAccountA)
		require.NoError(t, other.ReleaseAttempt(ctx, testAccountA, distinctClient(0)))
		require.True(t, reserveOn(t, other, testAccountA, testClientY))
	})

	t.Run("a reset forgets every attempt and every known client", func(t *testing.T) {
		store := newStore(t)
		require.True(t, reserveOn(t, store, testAccountA, testClientX))
		require.NoError(t, store.RecordSuccess(ctx, testAccountA, testClientX))
		for i := 0; i < testFailureLimit; i++ {
			require.True(t, reserveOn(t, store, testAccountA, testClientY))
		}
		exhaustAccountFrom(t, store, testAccountA, testFailureLimit)

		require.NoError(t, store.ResetAccount(ctx, testAccountA))

		require.True(t, reserveOn(t, store, testAccountA, testClientY), "the locked client is released")
		exhaustAccountFrom(t, store, testAccountA, 1)
		require.False(t, reserveOn(t, store, testAccountA, testClientX), "a client known before the reset is no longer known")
	})

	t.Run("parallel attempts never pass the limit", func(t *testing.T) {
		store := newStore(t)
		var allowed atomic.Int32
		var wg sync.WaitGroup
		for i := 0; i < testParallelAttempts; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				ok, err := store.ReserveAttempt(ctx, testAccountA, testClientX, testLimits)
				if err == nil && ok {
					allowed.Add(1)
				}
			}()
		}
		wg.Wait()
		require.EqualValues(t, testFailureLimit, allowed.Load())
	})
}

// exhaustAccountFrom spends what is left of the account-wide limit after used attempts.
func exhaustAccountFrom(t *testing.T, store authsvc.LoginAttemptStore, account string, used int) {
	t.Helper()
	for i := used; i < testAccountLimit; i++ {
		require.True(t, reserveOn(t, store, account, distinctClient(i)))
	}
}
