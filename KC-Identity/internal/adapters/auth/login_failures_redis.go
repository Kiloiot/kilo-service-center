package auth

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"time"

	"github.com/go-redis/redis/v8"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/config"
	authsvc "github.com/Kiloiot/kilo-service-center/KC-Identity/internal/services/auth"
)

// One hash per account: field "a" holds the account's "<count>:<window end ms>", "c:<client>" each
// client's, and "k:<client>" the end of a known client's standing in ms. Every script drops the
// fields that ended and keeps the key alive as long as its longest field, so ResetAccount is one DEL.
const loginAttemptsPrune = `
local time = redis.call('TIME')
local now_ms = tonumber(time[1]) * 1000 + math.floor(tonumber(time[2]) / 1000)
local fields = redis.call('HGETALL', KEYS[1])
for i = 1, #fields, 2 do
  local ends = tonumber(string.match(fields[i + 1], '(%d+)$'))
  if not ends or ends <= now_ms then redis.call('HDEL', KEYS[1], fields[i]) end
end
local function read(field, window_ms)
  local stored = redis.call('HGET', KEYS[1], field)
  if not stored then return 0, now_ms + window_ms end
  local count, ends = string.match(stored, '^(%d+):(%d+)$')
  return tonumber(count), tonumber(ends)
end
local function keep(ends)
  if redis.call('PTTL', KEYS[1]) < ends - now_ms then redis.call('PEXPIRE', KEYS[1], ends - now_ms) end
end
local function uncount(field)
  local count, ends = read(field, 0)
  if count > 0 then redis.call('HSET', KEYS[1], field, (count - 1) .. ':' .. ends) end
end
`

var (
	reserveAttempt = redis.NewScript(loginAttemptsPrune + `
local client_field, known_field = ARGV[1], ARGV[2]
local per_client, per_account, window_ms = tonumber(ARGV[3]), tonumber(ARGV[4]), tonumber(ARGV[5])
local client_count, client_ends = read(client_field, window_ms)
if client_count >= per_client then return 0 end
local account_count, account_ends = read('a', window_ms)
if account_count >= per_account and redis.call('HEXISTS', KEYS[1], known_field) == 0 then return 0 end
redis.call('HSET', KEYS[1], client_field, (client_count + 1) .. ':' .. client_ends,
  'a', (account_count + 1) .. ':' .. account_ends)
keep(math.max(client_ends, account_ends))
return 1`)

	releaseAttempt = redis.NewScript(loginAttemptsPrune + `
uncount(ARGV[1])
uncount('a')
return 1`)

	recordSuccess = redis.NewScript(loginAttemptsPrune + `
local known_ends = now_ms + tonumber(ARGV[3])
redis.call('HDEL', KEYS[1], ARGV[1])
uncount('a')
redis.call('HSET', KEYS[1], ARGV[2], known_ends)
keep(known_ends)
return 1`)
)

const (
	clientFieldPrefix = "c:"
	knownFieldPrefix  = "k:"
)

// RedisLoginFailureStore keeps per-account attempt counters and known
// clients in Redis, shared by every KC-Identity instance.
type RedisLoginFailureStore struct {
	redis    *RedisClient
	window   time.Duration
	knownFor time.Duration
}

var _ authsvc.LoginAttemptStore = (*RedisLoginFailureStore)(nil)

// NewRedisLoginFailureStore counts attempts for window and keeps a client
// that signed in known for knownFor.
func NewRedisLoginFailureStore(client *RedisClient, window, knownFor time.Duration) *RedisLoginFailureStore {
	return &RedisLoginFailureStore{redis: client, window: window, knownFor: knownFor}
}

// ReserveAttempt counts one attempt of client on account unless a limit refuses it.
func (s *RedisLoginFailureStore) ReserveAttempt(ctx context.Context, account, client string, limits authsvc.LoginLimits) (bool, error) {
	clientDigest := digest(client)
	reserved, err := reserveAttempt.Run(ctx, s.redis.client, []string{attemptsKey(account)},
		clientFieldPrefix+clientDigest, knownFieldPrefix+clientDigest,
		limits.PerClient, limits.PerAccount, s.window.Milliseconds()).Int()
	return reserved == 1, err
}

// ReleaseAttempt uncounts one reserved attempt; the windows keep running.
func (s *RedisLoginFailureStore) ReleaseAttempt(ctx context.Context, account, client string) error {
	return releaseAttempt.Run(ctx, s.redis.client, []string{attemptsKey(account)},
		clientFieldPrefix+digest(client)).Err()
}

// RecordSuccess forgets client's attempts, uncounts the reserved one from the
// account and keeps client known for knownFor.
func (s *RedisLoginFailureStore) RecordSuccess(ctx context.Context, account, client string) error {
	clientDigest := digest(client)
	return recordSuccess.Run(ctx, s.redis.client, []string{attemptsKey(account)},
		clientFieldPrefix+clientDigest, knownFieldPrefix+clientDigest, s.knownFor.Milliseconds()).Err()
}

// ResetAccount forgets every attempt and known client of account.
func (s *RedisLoginFailureStore) ResetAccount(ctx context.Context, account string) error {
	return s.redis.Del(ctx, attemptsKey(account))
}

// attemptsKey hashes the account so no email address is stored as a Redis key.
func attemptsKey(account string) string {
	return config.AuthRedisKeyPrefixLoginAttempts + digest(account)
}

func digest(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}
