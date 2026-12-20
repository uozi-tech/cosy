package settings

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDataBaseSSLMode(t *testing.T) {
	confPath := useSettings(t, testSection("database", [2]string{"SSLMode", "verify-full"}))
	assert.Empty(t, DataBaseSettings.GetSSLMode())
	Init(confPath)
	assert.Equal(t, "verify-full", DataBaseSettings.GetSSLMode())

	DataBaseSettings.SSLMode = "require"
	require.NoError(t, Save())
	DataBaseSettings.SSLMode = ""
	Init(confPath)
	assert.Equal(t, "require", DataBaseSettings.GetSSLMode())

	t.Setenv("DATABASE_SSL_MODE", "disable")
	Init(confPath)
	assert.Equal(t, "disable", DataBaseSettings.GetSSLMode())
}
