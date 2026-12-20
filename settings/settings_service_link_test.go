package settings

import (
	"bytes"
	"log"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestKubernetesServiceLinksAreIgnored(t *testing.T) {
	var output bytes.Buffer
	log.SetOutput(&output)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })

	type broker struct{ Port, Address string }
	custom := &broker{}
	Register("broker", custom)
	t.Cleanup(func() { sections.Delete("broker") })

	confPath := useSettings(t, "")
	ServerSettings.Port = 8080
	t.Setenv("SERVER_PORT", "tcp://10.96.0.12:80")
	t.Setenv("SERVER_PORT_80_TCP", "tcp://10.96.0.12:80")
	t.Setenv("DATABASE_PORT", "udp://10.96.0.13:5432")
	t.Setenv("BROKER_PORT", "tcp://10.96.0.14:1883")
	t.Setenv("BROKER_ADDRESS", "tcp://broker.example.com:1883")
	t.Setenv("UNRELATED_PORT", "tcp://10.96.0.15:80")
	Init(confPath)

	assert.Equal(t, uint(8080), ServerSettings.Port)
	assert.Zero(t, DataBaseSettings.Port)
	assert.Equal(t, broker{Address: "tcp://broker.example.com:1883"}, *custom)
	assert.Contains(t, output.String(), "ignoring SERVER_PORT=tcp://10.96.0.12:80")
	assert.Contains(t, output.String(), "SetEnvPrefix")
	assert.NotContains(t, output.String(), "UNRELATED_PORT")
}
