package settings

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Runs for every settings format: the password is hidden from JSON but still
// saved and loaded, and so are the connection options.
func TestRedisSettingsRoundTrip(t *testing.T) {
	previous := *RedisSettings
	t.Cleanup(func() { *RedisSettings = previous })
	SetEnvPrefix("COSY_REDIS_TEST_")
	t.Cleanup(func() { SetEnvPrefix("") })

	path := filepath.Join(t.TempDir(), "app.conf")
	require.NoError(t, os.WriteFile(path, nil, 0o600))
	Init(path)

	want := RedisConfig{
		Addr:                "redis.example.com:6380",
		Username:            "app",
		Password:            "secret",
		DB:                  2,
		Prefix:              "p",
		EnableTLS:           true,
		TLSRootCert:         "/etc/redis/ca.pem",
		TLSServerName:       "redis.internal",
		DialTimeoutSeconds:  1,
		ReadTimeoutSeconds:  2,
		WriteTimeoutSeconds: 3,
	}
	*RedisSettings = want
	require.NoError(t, Save())

	*RedisSettings = RedisConfig{}
	Init(path)
	assert.Equal(t, want, *RedisSettings)

	encoded, err := json.Marshal(RedisSettings)
	require.NoError(t, err)
	assert.NotContains(t, string(encoded), "secret")

	t.Setenv("COSY_REDIS_TEST_REDIS_USERNAME", "env-user")
	t.Setenv("COSY_REDIS_TEST_REDIS_ENABLE_TLS", "false")
	t.Setenv("COSY_REDIS_TEST_REDIS_TLS_ROOT_CERT", "env.pem")
	t.Setenv("COSY_REDIS_TEST_REDIS_TLS_SERVER_NAME", "env-name")
	t.Setenv("COSY_REDIS_TEST_REDIS_DIAL_TIMEOUT_SECONDS", "9")
	Init(path)
	assert.Equal(t, "env-user", RedisSettings.Username)
	assert.False(t, RedisSettings.EnableTLS)
	assert.Equal(t, "env.pem", RedisSettings.TLSRootCert)
	assert.Equal(t, "env-name", RedisSettings.TLSServerName)
	assert.Equal(t, 9, RedisSettings.DialTimeoutSeconds)
}
