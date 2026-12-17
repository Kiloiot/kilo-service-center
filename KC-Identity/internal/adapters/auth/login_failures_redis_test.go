package auth

import (
	"testing"
	"time"

	"github.com/go-redis/redis/v8"
	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/logger"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/testutil"
	authsvc "github.com/Kiloiot/kilo-service-center/KC-Identity/internal/services/auth"
)

const (
	testRedisImage        = "redis:7.4-alpine"
	testRedisPort         = "6379/tcp"
	testRedisReady        = "Ready to accept connections"
	testRedisStartTimeout = time.Minute
	testRedisShortWindow  = 300 * time.Millisecond
	// testLegacyFailuresKeyPrefix is the key prefix the attempts were stored under before the versioned one.
	testLegacyFailuresKeyPrefix = "auth:login_failures:"
)

func redisClientFor(t *testing.T) *redis.Client {
	t.Helper()
	if testing.Short() {
		t.Skip("Skipping integration test")
	}
	ctx := testutil.TestContext()
	container, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
		ContainerRequest: testcontainers.ContainerRequest{
			Image:        testRedisImage,
			ExposedPorts: []string{testRedisPort},
			WaitingFor:   wait.ForLog(testRedisReady).WithStartupTimeout(testRedisStartTimeout),
		},
		Started: true,
	})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, container.Terminate(ctx)) })
	endpoint, err := container.Endpoint(ctx, "")
	require.NoError(t, err)
	client := redis.NewClient(&redis.Options{Addr: endpoint})
	t.Cleanup(func() { require.NoError(t, client.Close()) })
	return client
}

func redisFailureStore(client *redis.Client, window, knownFor time.Duration) *RedisLoginFailureStore {
	return NewRedisLoginFailureStore(&RedisClient{client: client, logger: logger.NewNop()}, window, knownFor)
}

func TestRedisLoginFailureStore_Contract(t *testing.T) {
	client := redisClientFor(t)
	runLoginAttemptStoreContract(t, func(t *testing.T) authsvc.LoginAttemptStore {
		require.NoError(t, client.FlushAll(testutil.TestContext()).Err())
		return redisFailureStore(client, testFailureWindow, testKnownFor)
	})
}

func TestRedisLoginFailureStore_WindowsRunFromTheFirstAttemptAndTheKeyExpires(t *testing.T) {
	client := redisClientFor(t)
	store := redisFailureStore(client, testRedisShortWindow, testRedisShortWindow)
	ctx := testutil.TestContext()

	for i := 0; i < testFailureLimit; i++ {
		require.True(t, reserveOn(t, store, testAccountA, testClientX))
	}
	require.False(t, reserveOn(t, store, testAccountA, testClientX))
	exhaustAccountFrom(t, store, testAccountA, testFailureLimit)
	require.False(t, reserveOn(t, store, testAccountA, testClientY))

	time.Sleep(testRedisShortWindow + testRedisShortWindow/2)
	require.True(t, reserveOn(t, store, testAccountA, testClientX))
	require.True(t, reserveOn(t, store, testAccountA, testClientY))
	fields, err := client.HLen(ctx, attemptsKey(testAccountA)).Result()
	require.NoError(t, err)
	require.EqualValues(t, 3, fields, "the clients whose window ended are pruned: two live clients and the account")
	ttl, err := client.PTTL(ctx, attemptsKey(testAccountA)).Result()
	require.NoError(t, err)
	require.Positive(t, ttl, "the account's attempts always expire")
}

func TestRedisLoginFailureStore_AKnownClientIsForgottenAfterItsTTL(t *testing.T) {
	client := redisClientFor(t)
	store := redisFailureStore(client, testFailureWindow, testRedisShortWindow)
	ctx := testutil.TestContext()
	require.True(t, reserveOn(t, store, testAccountA, testClientX))
	require.NoError(t, store.RecordSuccess(ctx, testAccountA, testClientX))

	time.Sleep(testRedisShortWindow + testRedisShortWindow/2)
	exhaustAccount(t, store, testAccountA)
	require.False(t, reserveOn(t, store, testAccountA, testClientX))
}

// A counter left by the earlier format, a plain string under the unversioned
// prefix, must not break sign-in after an upgrade.
func TestRedisLoginFailureStore_IgnoresTheEarlierKeyFormat(t *testing.T) {
	client := redisClientFor(t)
	store := redisFailureStore(client, testFailureWindow, testKnownFor)
	ctx := testutil.TestContext()
	legacy := testLegacyFailuresKeyPrefix + digest(testAccountA)
	require.NoError(t, client.Set(ctx, legacy, testFailureLimit, testFailureWindow).Err())

	require.True(t, reserveOn(t, store, testAccountA, testClientX))
	require.NoError(t, store.ReleaseAttempt(ctx, testAccountA, testClientX))
	require.NoError(t, store.RecordSuccess(ctx, testAccountA, testClientX))
	require.NoError(t, store.ResetAccount(ctx, testAccountA))
}
