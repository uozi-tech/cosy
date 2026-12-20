package redis

import (
	"context"
	"fmt"
	"net"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/uozi-tech/cosy/settings"
)

// Del must not write the prefixed names into the slice of the caller, who may
// use it again, e.g. to retry.
func TestDelKeepsArguments(t *testing.T) {
	settings.Init("../app.ini")
	Init()

	keys := []string{generateRandomKey(10), generateRandomKey(10)}
	want := slices.Clone(keys)
	for range 2 {
		require.NoError(t, Set(keys[0], "v", 10*time.Second))
		require.NoError(t, Del(keys...))
		assert.Equal(t, want, keys)

		exists, err := Exists(want[0])
		require.NoError(t, err)
		assert.False(t, exists)
	}
}

// commandLog records the names of the commands sent to Redis.
type commandLog struct {
	mu    sync.Mutex
	names []string
}

func (l *commandLog) DialHook(next redis.DialHook) redis.DialHook { return next }

func (l *commandLog) ProcessHook(next redis.ProcessHook) redis.ProcessHook {
	return func(ctx context.Context, cmd redis.Cmder) error {
		l.mu.Lock()
		l.names = append(l.names, cmd.Name())
		l.mu.Unlock()
		return next(ctx, cmd)
	}
}

func (l *commandLog) ProcessPipelineHook(next redis.ProcessPipelineHook) redis.ProcessPipelineHook {
	return next
}

// Keys must find every key once and not use KEYS, which blocks the server for
// all its clients while it walks the whole keyspace.
func TestKeysScans(t *testing.T) {
	settings.Init("../app.ini")
	Init()
	log := &commandLog{}
	rdb.AddHook(log)

	scope := generateRandomKey(10)
	var want []string
	for i := range 2500 {
		want = append(want, fmt.Sprintf("%s:%d", scope, i))
		require.NoError(t, Set(want[i], i, 30*time.Second))
	}
	defer func() { require.NoError(t, Del(want...)) }()

	got, err := Keys(scope + ":*")
	require.NoError(t, err)
	assert.ElementsMatch(t, want, got)
	assert.NotContains(t, log.names, "keys")

	none, err := Keys(scope + "-nothing")
	require.NoError(t, err)
	assert.Equal(t, []string{}, none)
}

// unreachable points the package at a server that is not there.
func unreachable(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	require.NoError(t, listener.Close())

	previous := rdb
	rdb = redis.NewClient(&redis.Options{Addr: listener.Addr().String(), MaxRetries: -1, DialerRetries: 1})
	t.Cleanup(func() { rdb = previous })
}

// The prefix is a name, not a pattern: special characters in it must neither
// match the keys of another application nor break the result.
func TestKeysPrefixIsLiteral(t *testing.T) {
	settings.Init("../app.ini")
	scope := generateRandomKey(10)
	for _, prefix := range []string{"a*", "a?", "[ab]", "[^x]", `a\b`, "a]", "*", "a"} {
		t.Run(prefix, func(t *testing.T) {
			s := *settings.RedisSettings
			s.Prefix = scope + prefix
			withSettings(t, s)
			Init()

			// matched by the prefix if that were a pattern
			foreign := []string{scope + "a:key1", scope + "ab:key1", scope + "b:key1", scope + "abcdef:key1"}
			for _, key := range foreign {
				if key != buildKey("key1") {
					require.NoError(t, rdb.Set(ctx, key, 1, 10*time.Second).Err())
				}
			}
			defer rdb.Del(ctx, foreign...)
			require.NoError(t, Set("key1", 1, 10*time.Second))
			require.NoError(t, Set("key2", 1, 10*time.Second))
			require.NoError(t, Set("other", 1, 10*time.Second))
			defer func() { require.NoError(t, Del("key1", "key2", "other")) }()

			// the pattern of the caller still is one
			for pattern, want := range map[string][]string{
				"key?":    {"key1", "key2"},
				"key[2]":  {"key2"},
				"*":       {"key1", "key2", "other"},
				"missing": {},
			} {
				keys, err := Keys(pattern)
				require.NoError(t, err)
				assert.ElementsMatch(t, want, keys, pattern)
			}
		})
	}
}

func TestTTL(t *testing.T) {
	settings.Init("../app.ini")
	Init()

	key := generateRandomKey(10)
	assert.Equal(t, time.Duration(-2), TTL(key), "no such key")
	require.NoError(t, Set(key, "v", 0))
	defer func() { require.NoError(t, Del(key)) }()
	assert.Equal(t, time.Duration(-1), TTL(key), "never expires")

	require.NoError(t, Expire(key, 10*time.Second))
	ttl, err := TTLWithError(key)
	assert.NoError(t, err)
	assert.Greater(t, ttl, time.Duration(0))
	assert.LessOrEqual(t, ttl, 10*time.Second)

	t.Run("error", func(t *testing.T) {
		unreachable(t)
		ttl, err := TTLWithError(key)
		assert.Error(t, err)
		assert.Equal(t, time.Duration(0), ttl)
		assert.Equal(t, time.Duration(0), TTL(key))
	})
}

func TestKeysError(t *testing.T) {
	unreachable(t)
	keys, err := Keys("*")
	assert.Error(t, err)
	assert.Nil(t, keys)
}
