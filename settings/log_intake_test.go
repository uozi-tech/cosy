package settings

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestLogIntakeEnableNeedsURLTokenServiceAndAStore(t *testing.T) {
	full := LogIntake{URL: "http://127.0.0.1:9000", Token: "t", Service: "svc", APILogStoreID: "api"}
	assert.True(t, full.Enable())

	onlyDefault := full
	onlyDefault.APILogStoreID, onlyDefault.DefaultLogStoreID = "", "default"
	assert.True(t, onlyDefault.Enable())

	for name, mutate := range map[string]func(*LogIntake){
		"no url":     func(s *LogIntake) { s.URL = "" },
		"no token":   func(s *LogIntake) { s.Token = "" },
		"no service": func(s *LogIntake) { s.Service = "" },
		"no store":   func(s *LogIntake) { s.APILogStoreID = "" },
	} {
		s := full
		mutate(&s)
		assert.False(t, s.Enable(), name)
	}
	assert.False(t, (&LogIntake{}).Enable())
}

func TestLogIntakeGetSource(t *testing.T) {
	assert.Equal(t, "configured", (&LogIntake{Source: "configured"}).GetSource())
	s := &LogIntake{}
	if hostname, err := os.Hostname(); err == nil {
		assert.Equal(t, hostname, s.GetSource())
	}
	assert.Empty(t, s.Source)
}

func TestLogIntakeLimitsDefault(t *testing.T) {
	s := &LogIntake{}
	assert.Equal(t, DefaultLogIntakeMaxQueueBytes, s.QueueLimit())
	assert.Equal(t, DefaultLogIntakeMaxSpoolBytes, s.SpoolLimit())
	assert.Equal(t, DefaultLogIntakeFlushTimeout, s.FlushTimeout())

	s = &LogIntake{MaxQueueBytes: 1, MaxSpoolBytes: 2, FlushTimeoutSeconds: 3}
	assert.Equal(t, int64(1), s.QueueLimit())
	assert.Equal(t, int64(2), s.SpoolLimit())
	assert.Equal(t, 3*time.Second, s.FlushTimeout())

	s = &LogIntake{MaxQueueBytes: -1, MaxSpoolBytes: -1, FlushTimeoutSeconds: -1}
	assert.Equal(t, DefaultLogIntakeMaxQueueBytes, s.QueueLimit())
	assert.Equal(t, DefaultLogIntakeMaxSpoolBytes, s.SpoolLimit())
	assert.Equal(t, DefaultLogIntakeFlushTimeout, s.FlushTimeout())
}

// checkLogIntakeFileAndEnv loads a config of the build's format that sets
// every [log_intake] key except Token and SpoolDir, which come from the
// environment under the LOG_INTAKE_ prefix the section name derives, as do
// overrides of two file values.
func checkLogIntakeFileAndEnv(t *testing.T, fileName, content string) {
	t.Helper()
	previous := *LogIntakeSettings
	t.Cleanup(func() { *LogIntakeSettings = previous })
	*LogIntakeSettings = LogIntake{}
	SetEnvPrefix("")

	confPath := filepath.Join(t.TempDir(), fileName)
	if err := os.WriteFile(confPath, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LOG_INTAKE_TOKEN", "env-token")
	t.Setenv("LOG_INTAKE_SPOOL_DIR", "/var/spool/env")
	t.Setenv("LOG_INTAKE_API_LOG_STORE_ID", "env-api")
	t.Setenv("LOG_INTAKE_FLUSH_TIMEOUT_SECONDS", "9")

	Init(confPath)

	assert.Equal(t, LogIntake{
		URL:                 "http://log-store:9000",
		Token:               "env-token",
		APILogStoreID:       "env-api",
		DefaultLogStoreID:   "file-default",
		Service:             "file-service",
		Version:             "1.2.3",
		Source:              "file-host",
		SpoolDir:            "/var/spool/env",
		MaxQueueBytes:       1024,
		MaxSpoolBytes:       2048,
		FlushTimeoutSeconds: 9,
	}, *LogIntakeSettings)
	assert.True(t, LogIntakeSettings.Enable())
}

func TestLogIntakeEnvNamesForEveryField(t *testing.T) {
	previous := *LogIntakeSettings
	t.Cleanup(func() { *LogIntakeSettings = previous })
	*LogIntakeSettings = LogIntake{}
	SetEnvPrefix("")

	for k, v := range map[string]string{
		"LOG_INTAKE_URL":                   "http://u",
		"LOG_INTAKE_TOKEN":                 "tok",
		"LOG_INTAKE_API_LOG_STORE_ID":      "a",
		"LOG_INTAKE_DEFAULT_LOG_STORE_ID":  "d",
		"LOG_INTAKE_SERVICE":               "s",
		"LOG_INTAKE_VERSION":               "v",
		"LOG_INTAKE_SOURCE":                "h",
		"LOG_INTAKE_SPOOL_DIR":             "/sp",
		"LOG_INTAKE_MAX_QUEUE_BYTES":       "11",
		"LOG_INTAKE_MAX_SPOOL_BYTES":       "22",
		"LOG_INTAKE_FLUSH_TIMEOUT_SECONDS": "33",
	} {
		t.Setenv(k, v)
	}
	parseEnv(LogIntakeSettings, "LOG_INTAKE_")

	assert.Equal(t, LogIntake{
		URL: "http://u", Token: "tok", APILogStoreID: "a", DefaultLogStoreID: "d",
		Service: "s", Version: "v", Source: "h", SpoolDir: "/sp",
		MaxQueueBytes: 11, MaxSpoolBytes: 22, FlushTimeoutSeconds: 33,
	}, *LogIntakeSettings)
}
