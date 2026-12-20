package debug

import (
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var collectedAfterImport bool

// init runs after the ones of the package itself.
func init() {
	collectedAfterImport = IsMonitoringEnabled()
}

// resetMonitor turns the monitor off for the test, as in a process that has
// only imported the package.
func resetMonitor(t *testing.T) {
	t.Helper()
	previous := globalMonitorHub
	globalMonitorHub = nil
	autoInitOnce = sync.Once{}
	t.Cleanup(func() { globalMonitorHub = previous })
}

func setGinMode(t *testing.T, mode string) {
	t.Helper()
	previous := gin.Mode()
	gin.SetMode(mode)
	t.Cleanup(func() { gin.SetMode(previous) })
}

func TestImportDoesNotCollect(t *testing.T) {
	assert.False(t, collectedAfterImport)
}

func TestInitRouter_StartsCollecting(t *testing.T) {
	setGinMode(t, gin.DebugMode)
	resetMonitor(t)

	engine := gin.New()
	InitRouter(engine.Group("/"))

	assert.NotEmpty(t, engine.Routes())
	assert.True(t, IsMonitoringEnabled())
}

func TestInitRouter_KeepsTheConfiguredMonitor(t *testing.T) {
	setGinMode(t, gin.DebugMode)
	resetMonitor(t)
	require.NoError(t, InitDebugSystem(&MonitorConfig{HistoryGoroutineLimit: 1, HistoryRequestLimit: 1}))
	configured := GetMonitorHub()

	InitRouter(gin.New().Group("/"))

	assert.Same(t, configured, GetMonitorHub())
}

func TestInitRouter_ReleaseMode(t *testing.T) {
	setGinMode(t, gin.ReleaseMode)
	resetMonitor(t)

	engine := gin.New()
	InitRouter(engine.Group("/"))
	assert.Empty(t, engine.Routes())
	assert.False(t, IsMonitoringEnabled())

	InitRouter(engine.Group("/"), WithReleaseMode())
	assert.NotEmpty(t, engine.Routes())
	assert.True(t, IsMonitoringEnabled())
}

// The bundled UI sends no Authorization header, so what authenticates it has to
// reach every request by itself. A cookie does.
func TestInitRouter_UIWorksBehindACookie(t *testing.T) {
	setGinMode(t, gin.DebugMode)
	resetMonitor(t)
	engine := gin.New()
	InitRouter(engine.Group("/api", func(c *gin.Context) {
		if token, _ := c.Cookie("session"); token != "valid" {
			c.AbortWithStatus(http.StatusUnauthorized)
		}
	}))
	server := httptest.NewServer(engine)
	defer server.Close()

	for cookie, want := range map[string]int{"": http.StatusUnauthorized, "session=valid": http.StatusOK} {
		for _, path := range []string{"/ui/", "/ui/js/app.js", "/system", "/goroutines", "/requests", "/heap"} {
			req := httptest.NewRequest(http.MethodGet, "/api/debug"+path, nil)
			req.Header.Set("Cookie", cookie)
			w := httptest.NewRecorder()
			engine.ServeHTTP(w, req)
			assert.Equal(t, want, w.Code, path)
		}

		conn, resp, err := websocket.Dial(t.Context(), server.URL+"/api/debug/ws", &websocket.DialOptions{
			HTTPHeader: http.Header{"Cookie": {cookie}, "Origin": {server.URL}},
		})
		if want == http.StatusOK {
			require.NoError(t, err)
			_ = conn.CloseNow()
			assert.Eventually(t, func() bool { return len(GetMonitorHub().GetWSConnections()) == 0 }, 5*time.Second, time.Millisecond)
		} else {
			require.Error(t, err)
			assert.Equal(t, want, resp.StatusCode)
		}
	}
}
