package redis

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/samber/lo"
	"github.com/uozi-tech/cosy/logger"
	"github.com/uozi-tech/cosy/settings"
)

var rdb *redis.Client
var ctx = context.Background()

// scanCount is the number of keys Redis looks at per step of a scan
const scanCount = 1000

// escapeGlob makes Redis take the characters of a pattern literally
var escapeGlob = strings.NewReplacer(`\`, `\\`, "*", `\*`, "?", `\?`, "[", `\[`, "]", `\]`)

// Init initializes the Redis client
func Init() {
	opt, err := options()
	if err != nil {
		logger.Fatal(err)
	}
	rdb = redis.NewClient(opt)

	err = Set("Hello", "Cosy", 10*time.Second)
	if err != nil {
		logger.Fatal(err)
	}
	err = Del("Hello")
	if err != nil {
		logger.Fatal(err)
	}
}

// options translates the settings for go-redis
func options() (*redis.Options, error) {
	s := settings.RedisSettings
	opt := &redis.Options{
		Addr:         s.Addr,
		Username:     s.Username,
		Password:     s.Password,
		DB:           s.DB,
		DialTimeout:  time.Duration(max(s.DialTimeoutSeconds, 0)) * time.Second,
		ReadTimeout:  time.Duration(max(s.ReadTimeoutSeconds, 0)) * time.Second,
		WriteTimeout: time.Duration(max(s.WriteTimeoutSeconds, 0)) * time.Second,
	}
	if !s.EnableTLS {
		return opt, nil
	}

	opt.TLSConfig = &tls.Config{ServerName: s.TLSServerName}
	if s.TLSRootCert != "" {
		pem, err := os.ReadFile(s.TLSRootCert)
		if err != nil {
			return nil, fmt.Errorf("redis: read TLSRootCert: %w", err)
		}
		opt.TLSConfig.RootCAs = x509.NewCertPool()
		if !opt.TLSConfig.RootCAs.AppendCertsFromPEM(pem) {
			return nil, fmt.Errorf("redis: no certificate found in TLSRootCert %s", s.TLSRootCert)
		}
	}
	return opt, nil
}

// GetClient returns the Redis client
func GetClient() *redis.Client {
	return rdb
}

// buildKey builds a key with the prefix
func buildKey(key string) string {
	var sb strings.Builder
	sb.WriteString(settings.RedisSettings.Prefix)
	sb.WriteString(":")
	sb.WriteString(key)
	return sb.String()
}

// Get gets the value of a key
func Get(key string) (string, error) {
	return rdb.Get(ctx, buildKey(key)).Result()
}

// Incr increments a key
func Incr(key string) (int64, error) {
	return rdb.Incr(ctx, buildKey(key)).Result()
}

// Decr decrements a key
func Decr(key string) (int64, error) {
	return rdb.Decr(ctx, buildKey(key)).Result()
}

// Set sets a key with a value and expiration
func Set(key string, value any, exp time.Duration) error {
	return rdb.Set(ctx, buildKey(key), value, exp).Err()
}

// SetEx sets a key with a value and expiration if the key exists
func SetEx(key string, value any, exp time.Duration) error {
	return rdb.SetEx(ctx, buildKey(key), value, exp).Err()
}

// SetNx sets a key with a value and expiration if the key does not exist. The
// result tells whether it was set, false meaning that the key exists.
func SetNx(key string, value any, exp time.Duration) (bool, error) {
	return rdb.SetNX(ctx, buildKey(key), value, exp).Result()
}

// TTL gets the time to live of a key: -1 if it never expires, -2 if it does not
// exist. It logs an error and returns 0 if Redis cannot tell; use TTLWithError
// to handle that case.
func TTL(key string) time.Duration {
	ttl, err := TTLWithError(key)
	if err != nil {
		logger.Errorf("redis: ttl: %v", err)
	}
	return ttl
}

// TTLWithError gets the time to live of a key like TTL, or the reason why it
// cannot.
func TTLWithError(key string) (time.Duration, error) {
	return rdb.TTL(ctx, buildKey(key)).Result()
}

// Expire expires a key
func Expire(key string, exp time.Duration) error {
	return rdb.Expire(ctx, buildKey(key), exp).Err()
}

// Del deletes keys
func Del(key ...string) error {
	// the slice belongs to the caller, do not write into it
	keys := lo.Map(key, func(item string, _ int) string {
		return buildKey(item)
	})
	return rdb.Del(ctx, keys...).Err()
}

// Keys gets keys by pattern. It scans the keyspace in steps, so other clients
// are not held up; a key that is created or deleted meanwhile may be missing.
func Keys(pattern string) ([]string, error) {
	result := make([]string, 0)
	prefix := buildKey("")
	iter := rdb.Scan(ctx, 0, escapeGlob.Replace(prefix)+pattern, scanCount).Iterator()
	for iter.Next(ctx) {
		if key, ok := strings.CutPrefix(iter.Val(), prefix); ok {
			result = append(result, key)
		}
	}
	if err := iter.Err(); err != nil {
		return nil, err
	}
	// a scan may return a key more than once
	return lo.Uniq(result), nil
}

// Exists checks if a key exists
func Exists(key string) (ok bool, err error) {
	key = buildKey(key)
	var resp int64
	resp, err = rdb.Exists(ctx, key).Result()

	return resp == 1, err
}

// Do execute a command
func Do(command string, args ...any) (any, error) {
	argsSlice := append([]any{command}, args...)

	return rdb.Do(ctx, argsSlice...).Result()
}

// Eval evaluates a script
func Eval(script string, numKeys int, keys []string, args []any) (any, error) {
	if numKeys < 0 {
		return nil, errors.New("numKeys must be a non-negative number")
	}

	var slices = []any{script, numKeys}
	if len(keys) > 0 {
		for _, k := range keys {
			slices = append(slices, k)
		}
	}

	if args != nil {
		slices = append(slices, args...)
	}

	return Do("Eval", slices...)
}
