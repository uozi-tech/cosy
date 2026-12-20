package settings

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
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
