package settings

import (
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// defaultServer is what ServerSettings is before any test or file changes it.
var defaultServer = *ServerSettings

func TestServerDefaults(t *testing.T) {
	assert.Equal(t, Server{RunMode: "release", EnableH2: true}, defaultServer)
}

func TestRunModeSources(t *testing.T) {
	for name, tt := range map[string]struct{ content, env, want string }{
		"nothing":     {"", "", "release"},
		"empty":       {testSection("server", [2]string{"RunMode", ""}), "", "release"},
		"file":        {testSection("server", [2]string{"RunMode", "debug"}), "", "debug"},
		"environment": {testSection("server", [2]string{"RunMode", "release"}), "debug", "debug"},
	} {
		t.Run(name, func(t *testing.T) {
			confPath := useSettings(t, tt.content)
			t.Setenv("SERVER_RUN_MODE", tt.env)
			*ServerSettings = defaultServer
			Init(confPath)
			assert.Equal(t, tt.want, ServerSettings.RunMode)
		})
	}
}

func TestServerTimeouts(t *testing.T) {
	unset := &Server{}
	assert.Equal(t, 10*time.Second, unset.ReadHeaderTimeout())
	assert.Equal(t, 120*time.Second, unset.IdleTimeout())
	assert.Zero(t, unset.ReadTimeout())
	assert.Zero(t, unset.WriteTimeout())

	set := &Server{ReadHeaderTimeoutSeconds: 1, IdleTimeoutSeconds: 2, ReadTimeoutSeconds: 3, WriteTimeoutSeconds: 4}
	assert.Equal(t, 1*time.Second, set.ReadHeaderTimeout())
	assert.Equal(t, 2*time.Second, set.IdleTimeout())
	assert.Equal(t, 3*time.Second, set.ReadTimeout())
	assert.Equal(t, 4*time.Second, set.WriteTimeout())

	off := &Server{ReadHeaderTimeoutSeconds: -1, IdleTimeoutSeconds: -1}
	assert.Negative(t, off.ReadHeaderTimeout())
	assert.Negative(t, off.IdleTimeout())
}

func TestTrustedProxiesRoundTrip(t *testing.T) {
	confPath := useSettings(t, "")
	Init(confPath)
	ServerSettings.TrustedProxies = []string{"10.0.0.0/8", "127.0.0.1", "::1"}
	require.NoError(t, Save())
	ServerSettings.TrustedProxies = nil
	Init(confPath)
	assert.Equal(t, []string{"10.0.0.0/8", "127.0.0.1", "::1"}, ServerSettings.TrustedProxies)

	t.Setenv("SERVER_TRUSTED_PROXIES", "192.168.0.0/16,172.16.0.1")
	Init(confPath)
	assert.Equal(t, []string{"192.168.0.0/16", "172.16.0.1"}, ServerSettings.TrustedProxies)

	require.NoError(t, Save())
	assert.NotContains(t, readFile(t, confPath), "192.168.0.0")

	require.NoError(t, os.Unsetenv("SERVER_TRUSTED_PROXIES"))
	Init(confPath)
	ServerSettings.TrustedProxies = nil
	require.NoError(t, Save())
	Init(confPath)
	assert.Empty(t, ServerSettings.TrustedProxies, "a proxy that was removed must not come back")
}
