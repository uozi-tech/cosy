package router

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/uozi-tech/cosy/logger"
	"github.com/uozi-tech/cosy/settings"
)

// useServerSettings lets a test change ServerSettings.
func useServerSettings(t *testing.T, change func(*settings.Server)) {
	t.Helper()
	previous := *settings.ServerSettings
	t.Cleanup(func() { *settings.ServerSettings = previous })
	change(settings.ServerSettings)
}

// captureErrorLog redirects what the logger writes, stdout and stderr, until the
// function it returns is called, which returns it.
func captureErrorLog(t *testing.T) func() string {
	t.Helper()
	stdout, stderr := os.Stdout, os.Stderr
	file, err := os.CreateTemp(t.TempDir(), "log")
	require.NoError(t, err)
	restore := func() {
		os.Stdout, os.Stderr = stdout, stderr
		logger.Init(gin.TestMode)
	}
	t.Cleanup(restore)

	os.Stdout, os.Stderr = file, file
	logger.Init(gin.TestMode)
	return func() string {
		restore()
		_, err := file.Seek(0, io.SeekStart)
		require.NoError(t, err)
		output, err := io.ReadAll(file)
		require.NoError(t, err)
		return string(output)
	}
}

// clientIP returns what c.ClientIP() is for a request from peer.
func clientIP(peer string, header ...string) string {
	request := httptest.NewRequest(http.MethodGet, "/ip", nil)
	request.RemoteAddr = peer + ":1234"
	for i := 0; i < len(header); i += 2 {
		request.Header.Set(header[i], header[i+1])
	}
	response := httptest.NewRecorder()
	GetEngine().ServeHTTP(response, request)
	return response.Body.String()
}

func initWithProxies(t *testing.T, proxies ...string) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	useServerSettings(t, func(s *settings.Server) { s.TrustedProxies = proxies })
	require.NoError(t, Init())
	GetEngine().GET("/ip", func(c *gin.Context) { c.String(http.StatusOK, c.ClientIP()) })
}

func TestClientIPTrustsNoProxyByDefault(t *testing.T) {
	initWithProxies(t)
	assert.Equal(t, "203.0.113.9", clientIP("203.0.113.9", "X-Forwarded-For", "198.51.100.1"))
	assert.Equal(t, "127.0.0.1", clientIP("127.0.0.1", "X-Real-IP", "198.51.100.1"))
}

func TestClientIPTrustsConfiguredProxies(t *testing.T) {
	initWithProxies(t, "10.0.0.0/8", " 192.0.2.1 ", "")
	assert.Equal(t, "198.51.100.1", clientIP("10.1.2.3", "X-Forwarded-For", "198.51.100.1"))
	assert.Equal(t, "198.51.100.1", clientIP("192.0.2.1", "X-Real-IP", "198.51.100.1"))
	assert.Equal(t, "198.51.100.1", clientIP("10.1.2.3", "X-Forwarded-For", "6.6.6.6, 198.51.100.1, 10.4.5.6"))
	assert.Equal(t, "203.0.113.9", clientIP("203.0.113.9", "X-Forwarded-For", "198.51.100.1"))
}

func TestUntrustedForwardingHeaderIsWarnedAboutOnce(t *testing.T) {
	logged := captureErrorLog(t)
	initWithProxies(t, "10.0.0.0/8")
	clientIP("203.0.113.9")
	clientIP("10.1.2.3", "X-Forwarded-For", "198.51.100.1")
	clientIP("203.0.113.9", "X-Forwarded-For", "unknown")
	clientIP("203.0.113.9", "X-Forwarded-For", "203.0.113.9")
	clientIP("203.0.113.10", "X-Forwarded-For", "198.51.100.1")
	clientIP("203.0.113.11", "X-Forwarded-For", "198.51.100.1")

	output := logged()
	assert.Equal(t, 1, strings.Count(output, "TrustedProxies"), output)
	assert.Contains(t, output, "203.0.113.10")
	assert.Contains(t, output, "X-Forwarded-For")
}

func TestInitReportsAnInvalidTrustedProxy(t *testing.T) {
	gin.SetMode(gin.TestMode)
	useServerSettings(t, func(s *settings.Server) { s.TrustedProxies = []string{"10.0.0.0/8", "nginx"} })
	err := Init()
	assert.ErrorContains(t, err, "TrustedProxies")
	assert.ErrorContains(t, err, "nginx")

	GetEngine().GET("/ip", func(c *gin.Context) { c.String(http.StatusOK, c.ClientIP()) })
	assert.Equal(t, "10.1.2.3", clientIP("10.1.2.3", "X-Forwarded-For", "198.51.100.1"))
}
