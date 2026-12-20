package debug

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/uozi-tech/cosy/kernel"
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

func TestStaticFiles_Headers(t *testing.T) {
	_, server := startDebugServer(t)
	for path, contentType := range map[string]string{
		"/":                           "text/html; charset=utf-8",
		"/index.html":                 "text/html; charset=utf-8",
		"/js/app.js":                  "text/javascript; charset=utf-8",
		"/css/app.css":                "text/css; charset=utf-8",
		"/assets/logo.svg":            "image/svg+xml",
		"/fonts/bootstrap-icons.woff": "font/woff",
		"/missing.html":               "",
	} {
		resp, err := http.Get(server.URL + "/debug/ui" + path)
		require.NoError(t, err)
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()

		if contentType != "" {
			assert.Equal(t, http.StatusOK, resp.StatusCode, path)
			assert.Equal(t, contentType, resp.Header.Get("Content-Type"), path)
		}
		assert.Contains(t, resp.Header.Get("Content-Security-Policy"), "script-src 'self';", path)
		assert.Equal(t, "SAMEORIGIN", resp.Header.Get("X-Frame-Options"), path)
		assert.Equal(t, "nosniff", resp.Header.Get("X-Content-Type-Options"), path)
	}
}

func getJSON(t *testing.T, server *httptest.Server, path string, target any) {
	t.Helper()
	resp, err := http.Get(server.URL + "/debug" + path)
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode, path)
	require.NoError(t, json.NewDecoder(resp.Body).Decode(target))
}

// blockedInTest is a goroutine the tests can find by its name.
func blockedInTest(stop <-chan struct{}) {
	<-stop
}

func TestGoroutines_AreNotKept(t *testing.T) {
	hub, server := startDebugServer(t)
	stop := make(chan struct{})
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		blockedInTest(stop)
	}()

	find := func(path string) string {
		var list struct {
			Data []kernel.GoroutineTrace `json:"data"`
		}
		getJSON(t, server, path, &list)
		for i := range list.Data {
			if strings.Contains(list.Data[i].Stack, "debug.blockedInTest(") {
				return list.Data[i].ID
			}
		}
		return ""
	}

	var id string
	require.Eventually(t, func() bool {
		id = find("/goroutines")
		return id != ""
	}, 5*time.Second, 10*time.Millisecond)
	assert.Equal(t, id, find("/goroutines?type=active"))
	assert.Equal(t, id, find("/goroutines/active"))
	assert.Empty(t, find("/goroutines?type=history"))
	assert.Empty(t, hub.GetActiveGoroutines(), "listing the goroutines must not keep them")

	var monitor struct {
		ActiveGoroutines []kernel.GoroutineTrace `json:"active_goroutines"`
	}
	getJSON(t, server, "/monitor", &monitor)
	assert.NotEmpty(t, monitor.ActiveGoroutines)

	var detail kernel.GoroutineTrace
	getJSON(t, server, "/goroutine/"+id, &detail)
	assert.Equal(t, id, detail.ID)
	assert.Contains(t, detail.Stack, "debug.blockedInTest(")

	close(stop)
	<-finished
	require.Eventually(t, func() bool { return find("/goroutines") == "" }, 5*time.Second, 10*time.Millisecond)
	detail = kernel.GoroutineTrace{}
	getJSON(t, server, "/goroutine/"+id, &detail)
	assert.Equal(t, "completed", detail.Status)
	assert.NotContains(t, detail.Stack, "debug.blockedInTest(")
}

func TestUpdateGoroutine_ForgetsAFinishedGoroutine(t *testing.T) {
	hub, _ := startDebugServer(t)
	for _, status := range []string{"Completed", "Failed", "completed", "failed"} {
		hub.RegisterGoroutine(&kernel.GoroutineTrace{ID: status, Status: "running"}, "")
		hub.UpdateGoroutine(status, map[string]any{"status": status})
	}
	assert.Empty(t, hub.GetActiveGoroutines())
	assert.Len(t, hub.GetHistoryGoroutines(10), 4)
}
