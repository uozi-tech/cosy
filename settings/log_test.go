package settings

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestLogFilePerm(t *testing.T) {
	for value, want := range map[string]os.FileMode{"": 0o644, "0640": 0o640, "640": 0o640, "0o600": 0o600, "0777": 0o777} {
		got, err := (&LogConfig{FileMode: value}).FilePerm()
		assert.NoError(t, err, value)
		assert.Equal(t, want, got, value)
	}
	// YAML reads 0640 without quotes as the number 416.
	for _, value := range []string{"rw-r-----", "0x1a0", "-1", "0", "0440", "0999", "01777", "416"} {
		_, err := (&LogConfig{FileMode: value}).FilePerm()
		assert.ErrorContains(t, err, value)
	}
}

func TestSLSFlushTimeout(t *testing.T) {
	assert.Equal(t, DefaultSLSFlushTimeout, (&SLS{}).FlushTimeout())
	assert.Equal(t, DefaultSLSFlushTimeout, (&SLS{FlushTimeoutSeconds: -1}).FlushTimeout())
	assert.Equal(t, 3*time.Second, (&SLS{FlushTimeoutSeconds: 3}).FlushTimeout())
}

// checkLogFileAndEnv loads content, a config of the build's format that sets
// FileMode to 0640, ShowSQLValues to true and the SLS flush timeout to 7, and
// then lets the environment override them.
func checkLogFileAndEnv(t *testing.T, fileName, content string) {
	t.Helper()
	previousLog, previousSLS := *LogSettings, *SLSSettings
	t.Cleanup(func() { *LogSettings, *SLSSettings = previousLog, previousSLS })
	SetEnvPrefix("")
	confPath := filepath.Join(t.TempDir(), fileName)
	if err := os.WriteFile(confPath, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	Init(confPath)
	assert.Equal(t, "0640", LogSettings.FileMode)
	assert.True(t, LogSettings.ShowSQLValues)
	assert.Equal(t, 7, SLSSettings.FlushTimeoutSeconds)

	t.Setenv("LOG_FILE_MODE", "0600")
	t.Setenv("LOG_SHOW_SQL_VALUES", "false")
	t.Setenv("SLS_FLUSH_TIMEOUT_SECONDS", "9")
	Init(confPath)
	assert.Equal(t, "0600", LogSettings.FileMode)
	assert.False(t, LogSettings.ShowSQLValues)
	assert.Equal(t, 9, SLSSettings.FlushTimeoutSeconds)
}
