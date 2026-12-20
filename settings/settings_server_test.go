package settings

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// defaultServer is what ServerSettings is before any test or file changes it.
var defaultServer = *ServerSettings

func TestServerDefaults(t *testing.T) {
	assert.Equal(t, Server{RunMode: "release"}, defaultServer)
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
