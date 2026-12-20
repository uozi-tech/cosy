package debug

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/uozi-tech/cosy/kernel"
)

// startDebugServer serves the debug routes with a monitor hub of its own.
func startDebugServer(t *testing.T, opts ...RouterOption) (*MonitorHub, *httptest.Server) {
	t.Helper()
	gin.SetMode(gin.TestMode)

	previous := globalMonitorHub
	InitMonitorHub(&MonitorConfig{HistoryGoroutineLimit: 10, HistoryRequestLimit: 10})
	hub := globalMonitorHub

	engine := gin.New()
	InitRouter(engine.Group("/"), opts...)
	server := httptest.NewServer(engine)
	t.Cleanup(func() {
		for _, conn := range hub.GetWSConnections() {
			conn.close()
		}
		server.Close()
		globalMonitorHub = previous
	})
	return hub, server
}

func dialDebug(t *testing.T, server *httptest.Server) *websocket.Conn {
	t.Helper()
	conn, _, err := websocket.Dial(t.Context(), server.URL+"/debug/ws", &websocket.DialOptions{
		HTTPHeader: http.Header{"Origin": {server.URL}, "User-Agent": {"cosy-test"}},
	})
	require.NoError(t, err)
	conn.SetReadLimit(-1)
	t.Cleanup(func() { _ = conn.CloseNow() })
	return conn
}

func send(t *testing.T, conn *websocket.Conn, messageType string, data any) {
	t.Helper()
	require.NoError(t, wsjson.Write(t.Context(), conn, WSMessage{Type: messageType, Data: data}))
}

// waitHandled returns once the server has handled everything sent before it.
func waitHandled(t *testing.T, conn *websocket.Conn) {
	t.Helper()
	send(t, conn, "ping", nil)
	assert.Equal(t, "pong", receive(t, conn).Type)
}

func receive(t *testing.T, conn *websocket.Conn) WSMessage {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	var message WSMessage
	require.NoError(t, wsjson.Read(ctx, conn, &message))
	return message
}

func TestWebSocket_ChecksTheOrigin(t *testing.T) {
	const own = "own origin"
	for name, tt := range map[string]struct {
		patterns []string
		origin   string
		want     int
	}{
		"same origin":               {nil, own, http.StatusSwitchingProtocols},
		"no browser":                {nil, "", http.StatusSwitchingProtocols},
		"other site":                {nil, "https://elsewhere.example", http.StatusForbidden},
		"opaque":                    {nil, "null", http.StatusForbidden},
		"allowed host":              {[]string{"elsewhere.example"}, "https://elsewhere.example", http.StatusSwitchingProtocols},
		"allowed origin":            {[]string{"https://*.example"}, "https://elsewhere.example", http.StatusSwitchingProtocols},
		"allowed with other scheme": {[]string{"https://elsewhere.example"}, "http://elsewhere.example", http.StatusForbidden},
		"same origin with patterns": {[]string{"elsewhere.example"}, own, http.StatusSwitchingProtocols},
		"not the allowed one":       {[]string{"elsewhere.example"}, "https://evil.example", http.StatusForbidden},
	} {
		t.Run(name, func(t *testing.T) {
			_, server := startDebugServer(t, WithOriginPatterns(tt.patterns...))
			header := http.Header{}
			if tt.origin == own {
				header.Set("Origin", server.URL)
			} else if tt.origin != "" {
				header.Set("Origin", tt.origin)
			}

			conn, resp, err := websocket.Dial(t.Context(), server.URL+"/debug/ws", &websocket.DialOptions{HTTPHeader: header})
			if err == nil {
				defer conn.CloseNow()
			}
			require.NotNil(t, resp)
			assert.Equal(t, tt.want, resp.StatusCode)
		})
	}
}

func TestWebSocket_SendsWhatTheClientSubscribedTo(t *testing.T) {
	hub, server := startDebugServer(t)
	conn := dialDebug(t, server)

	send(t, conn, "get_stats", nil)
	assert.Equal(t, "stats", receive(t, conn).Type)

	send(t, conn, "subscribe", map[string]any{"subscribe_requests": true})
	waitHandled(t, conn)
	hub.broadcastStats()
	hub.BroadcastGoroutineUpdate(&EnhancedGoroutineTrace{GoroutineTrace: &kernel.GoroutineTrace{}})
	hub.BroadcastRequestUpdate(&RequestTrace{RequestID: "wanted"})

	message := receive(t, conn)
	assert.Equal(t, "request_update", message.Type)
	assert.Equal(t, "wanted", message.Data.(map[string]any)["request_id"])

	send(t, conn, "unsubscribe", nil)
	waitHandled(t, conn)
	hub.BroadcastRequestUpdate(&RequestTrace{})
	waitHandled(t, conn)
}

func TestWebSocket_ListsConnections(t *testing.T) {
	_, server := startDebugServer(t)
	conn := dialDebug(t, server)
	send(t, conn, "subscribe", map[string]any{"subscribe_stats": true})
	waitHandled(t, conn)

	resp, err := http.Get(server.URL + "/debug/connections")
	require.NoError(t, err)
	defer resp.Body.Close()
	var got struct {
		Connections []map[string]any `json:"connections"`
		Total       int              `json:"total"`
	}
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&got))

	require.Equal(t, 1, got.Total)
	listed := got.Connections[0]
	assert.Equal(t, "cosy-test", listed["user_agent"])
	assert.Equal(t, true, listed["filters"].(map[string]any)["subscribe_stats"])
	for _, key := range []string{"id", "created_at", "last_ping", "client_ip"} {
		assert.NotEmpty(t, listed[key], key)
	}
	assert.Len(t, listed, 6)
}

func TestWebSocket_ForgetsAClientThatLeft(t *testing.T) {
	hub, server := startDebugServer(t)
	for name, leave := range map[string]func(*websocket.Conn) error{
		"closing handshake": func(conn *websocket.Conn) error { return conn.Close(websocket.StatusNormalClosure, "") },
		"dropped":           (*websocket.Conn).CloseNow,
		"message too big": func(conn *websocket.Conn) error {
			return conn.Write(t.Context(), websocket.MessageText, []byte(strings.Repeat("x", wsReadLimit+1)))
		},
	} {
		t.Run(name, func(t *testing.T) {
			conn := dialDebug(t, server)
			require.Eventually(t, func() bool { return len(hub.GetWSConnections()) == 1 }, 5*time.Second, time.Millisecond)
			require.NoError(t, leave(conn))
			assert.Eventually(t, func() bool { return len(hub.GetWSConnections()) == 0 }, 5*time.Second, time.Millisecond)
		})
	}
}

// Broadcasting while a connection closed used to send on a closed channel,
// which takes the whole process down.
func TestWebSocket_BroadcastsWhileClientsComeAndGo(t *testing.T) {
	hub, server := startDebugServer(t)
	stop := make(chan struct{})
	var broadcasters sync.WaitGroup
	for range 4 {
		broadcasters.Go(func() {
			for {
				select {
				case <-stop:
					return
				default:
					hub.BroadcastRequestUpdate(&RequestTrace{RequestID: "r"})
					_, _ = json.Marshal(hub.GetWSConnections())
				}
			}
		})
	}

	var clients sync.WaitGroup
	for range 20 {
		clients.Go(func() {
			conn, _, err := websocket.Dial(t.Context(), server.URL+"/debug/ws", nil)
			if !assert.NoError(t, err) {
				return
			}
			defer conn.CloseNow()
			_ = wsjson.Write(t.Context(), conn, WSMessage{Type: "subscribe", Data: map[string]any{"subscribe_requests": true}})
			_, _, _ = conn.Read(t.Context())
		})
	}
	clients.Wait()
	close(stop)
	broadcasters.Wait()

	assert.Eventually(t, func() bool { return len(hub.GetWSConnections()) == 0 }, 10*time.Second, 5*time.Millisecond)
}

func TestWebSocket_DisconnectsASlowClient(t *testing.T) {
	hub, server := startDebugServer(t)
	conn := dialDebug(t, server)
	send(t, conn, "subscribe", map[string]any{"subscribe_requests": true})
	waitHandled(t, conn)

	// The client stops reading: the socket buffers fill up, then the queue.
	trace := &RequestTrace{RespBody: strings.Repeat("x", 64<<10)}
	start := time.Now()
	for range 2000 {
		if len(hub.GetWSConnections()) == 0 {
			break
		}
		hub.BroadcastRequestUpdate(trace)
	}

	assert.Empty(t, hub.GetWSConnections())
	assert.Less(t, time.Since(start), 5*time.Second, "a broadcast must not wait for the client")
}

func TestWebSocket_PingLoop(t *testing.T) {
	serve := func(t *testing.T, opts *websocket.DialOptions) (*WSConnection, *websocket.Conn) {
		t.Helper()
		accepted := make(chan *websocket.Conn, 1)
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			conn, err := websocket.Accept(w, r, nil)
			if assert.NoError(t, err) {
				accepted <- conn
			}
		}))
		t.Cleanup(server.Close)
		client, _, err := websocket.Dial(t.Context(), server.URL, opts)
		require.NoError(t, err)
		t.Cleanup(func() { _ = client.CloseNow() })
		ws := newWSConnection(<-accepted, "", "")
		t.Cleanup(ws.close)
		go ws.readLoop()
		return ws, client
	}

	isClosed := func(ws *WSConnection) func() bool {
		return func() bool {
			select {
			case <-ws.done:
				return true
			default:
				return false
			}
		}
	}

	t.Run("a client that answers stays connected", func(t *testing.T) {
		ws, client := serve(t, nil)
		connected := ws.LastPing
		client.CloseRead(t.Context()) // answers pings
		go ws.pingLoop(5*time.Millisecond, 5*time.Second)

		assert.Eventually(t, func() bool {
			ws.mutex.Lock()
			defer ws.mutex.Unlock()
			return ws.LastPing.After(connected)
		}, 5*time.Second, time.Millisecond)
		assert.False(t, isClosed(ws)())
	})

	t.Run("a client that is there but does not answer is closed", func(t *testing.T) {
		pinged := make(chan struct{}, 1)
		ws, client := serve(t, &websocket.DialOptions{
			OnPingReceived: func(context.Context, []byte) bool {
				select {
				case pinged <- struct{}{}:
				default:
				}
				return false
			},
		})
		client.CloseRead(t.Context())
		go ws.pingLoop(5*time.Millisecond, 50*time.Millisecond)

		assert.Eventually(t, isClosed(ws), 5*time.Second, time.Millisecond)
		assert.Len(t, pinged, 1, "closed for another reason than the missing answer")
	})
}

func TestWebSocket_TellsTheClientWhenItCloses(t *testing.T) {
	hub, server := startDebugServer(t)
	conn := dialDebug(t, server)
	waitHandled(t, conn)

	for _, connection := range hub.GetWSConnections() {
		connection.close()
	}

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	_, _, err := conn.Read(ctx)
	assert.Equal(t, websocket.StatusNormalClosure, websocket.CloseStatus(err), "%v", err)
}

// Only the race detector can see this fail: what is sent used to be encoded
// later, while the next update was already changing it.
func TestWebSocket_BroadcastsWhileDataChanges(t *testing.T) {
	hub, server := startDebugServer(t)
	hub.config.EnableRealtime = true
	conn := dialDebug(t, server)
	send(t, conn, "subscribe", map[string]any{"subscribe_requests": true, "subscribe_stats": true})
	waitHandled(t, conn)

	const requests = 50
	for range requests {
		send(t, conn, "get_stats", nil)
		hub.RegisterRequest("r", "GET", "/", "", "")
		hub.broadcastStats()
		hub.UpdateRequest("r", map[string]any{"resp_status_code": "200"})
	}

	statuses := map[any]int{}
	for range 4 * requests {
		if message := receive(t, conn); message.Type == "request_update" {
			statuses[message.Data.(map[string]any)["status"]]++
		}
	}
	assert.Equal(t, map[any]int{"active": requests, "Completed": requests}, statuses)
}

// unencodable makes whoever encodes it panic.
type unencodable struct{}

func (unencodable) MarshalJSON() ([]byte, error) { panic("unencodable") }

// A panic in one of these goroutines would end the whole process.
func TestWebSocket_SurvivesAPanic(t *testing.T) {
	closed := func(t *testing.T, conn *websocket.Conn) {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		_, _, err := conn.Read(ctx)
		assert.Error(t, err)
		assert.NoError(t, ctx.Err(), "the connection must be closed")
	}

	t.Run("read loop", func(t *testing.T) {
		hub, server := startDebugServer(t)
		conn := dialDebug(t, server)
		waitHandled(t, conn)
		hub.statsMutex.Lock()
		hub.stats = nil
		hub.statsMutex.Unlock()

		send(t, conn, "get_stats", nil)
		closed(t, conn)
		assert.Empty(t, hub.GetWSConnections())
	})

	t.Run("write loop", func(t *testing.T) {
		hub, server := startDebugServer(t)
		conn := dialDebug(t, server)
		waitHandled(t, conn)

		hub.GetWSConnections()[0].sendMessage(WSMessage{Type: "broken", Data: unencodable{}})
		closed(t, conn)
		assert.Empty(t, hub.GetWSConnections())
	})

	t.Run("broadcast", func(t *testing.T) {
		hub, server := startDebugServer(t)
		conn := dialDebug(t, server)
		waitHandled(t, conn)

		assert.NotPanics(t, func() {
			hub.broadcast("broken", unencodable{}, func(*WSFilter) bool { return true })
		})
		waitHandled(t, conn)

		hub.stats = nil
		assert.NotPanics(t, hub.broadcastStats)
	})
}

func TestMatchesFilters(t *testing.T) {
	hub := &MonitorHub{}
	request := &RequestTrace{ReqMethod: "GET", RespStatusCode: "404", UserID: "7", Duration: 50}
	for name, tt := range map[string]struct {
		filter WSFilter
		want   bool
	}{
		"none":             {WSFilter{}, true},
		"method":           {WSFilter{RequestMethods: []string{"POST", "GET"}}, true},
		"other method":     {WSFilter{RequestMethods: []string{"POST"}}, false},
		"status":           {WSFilter{StatusCodes: []int{200, 404}}, true},
		"other status":     {WSFilter{StatusCodes: []int{200}}, false},
		"user":             {WSFilter{UserIDs: []string{"7"}}, true},
		"other user":       {WSFilter{UserIDs: []string{"8"}}, false},
		"duration range":   {WSFilter{MinDuration: 50, MaxDuration: 50}, true},
		"too short":        {WSFilter{MinDuration: 51}, false},
		"too long":         {WSFilter{MaxDuration: 49}, false},
		"one of two fails": {WSFilter{RequestMethods: []string{"GET"}, StatusCodes: []int{200}}, false},
	} {
		assert.Equal(t, tt.want, hub.matchesRequestFilter(request, &tt.filter), "request: "+name)
	}

	goroutine := &EnhancedGoroutineTrace{
		GoroutineTrace: &kernel.GoroutineTrace{Status: "active"},
		CPUUsage:       0.5, MemoryUsage: 100, Tags: map[string]string{"a": "1", "b": "2"},
	}
	for name, tt := range map[string]struct {
		filter WSFilter
		want   bool
	}{
		"none":          {WSFilter{}, true},
		"status":        {WSFilter{GoroutineStatus: []string{"active"}}, true},
		"other status":  {WSFilter{GoroutineStatus: []string{"failed"}}, false},
		"tags":          {WSFilter{Tags: map[string]string{"a": "1", "b": "2"}}, true},
		"other tag":     {WSFilter{Tags: map[string]string{"a": "2"}}, false},
		"missing tag":   {WSFilter{Tags: map[string]string{"c": ""}}, false},
		"enough cpu":    {WSFilter{MinCPUUsage: 0.5}, true},
		"too idle":      {WSFilter{MinCPUUsage: 0.6}, false},
		"enough memory": {WSFilter{MinMemoryUsage: 100}, true},
		"too small":     {WSFilter{MinMemoryUsage: 101}, false},
	} {
		assert.Equal(t, tt.want, hub.matchesGoroutineFilter(goroutine, &tt.filter), "goroutine: "+name)
	}
}
