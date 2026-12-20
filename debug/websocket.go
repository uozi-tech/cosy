package debug

import (
	"context"
	"encoding/json"
	"log"
	"runtime/debug"
	"slices"
	"strconv"
	"sync"
	"time"
	"uuid"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/gin-gonic/gin"
)

const (
	wsReadLimit    = 512
	wsWriteTimeout = 10 * time.Second
	wsPingInterval = 54 * time.Second
	wsPongTimeout  = 10 * time.Second
)

// WSConnection WebSocket connection
type WSConnection struct {
	ID        string          `json:"id"`
	Conn      *websocket.Conn `json:"-"`
	Send      chan WSMessage  `json:"-"`
	Filters   *WSFilter       `json:"filters"`
	CreatedAt time.Time       `json:"created_at"`
	LastPing  time.Time       `json:"last_ping"`
	UserAgent string          `json:"user_agent"`
	ClientIP  string          `json:"client_ip"`

	mutex     sync.Mutex // guards Filters and LastPing
	closeOnce sync.Once
	done      chan struct{} // closed when the connection is; Send never is
}

// MarshalJSON lets the connection be listed while it is in use.
func (ws *WSConnection) MarshalJSON() ([]byte, error) {
	type plain WSConnection

	ws.mutex.Lock()
	defer ws.mutex.Unlock()
	return json.Marshal((*plain)(ws))
}

// WSMessage WebSocket message
type WSMessage struct {
	Type      string `json:"type"`
	Data      any    `json:"data"`
	Timestamp int64  `json:"timestamp"`
}

// WSFilter WebSocket filter
type WSFilter struct {
	// Subscription types
	SubscribeGoroutines bool `json:"subscribe_goroutines"`
	SubscribeRequests   bool `json:"subscribe_requests"`
	SubscribeStats      bool `json:"subscribe_stats"`
	SubscribeSystem     bool `json:"subscribe_system"`

	// Filter conditions
	GoroutineStatus []string          `json:"goroutine_status,omitempty"`
	RequestMethods  []string          `json:"request_methods,omitempty"`
	StatusCodes     []int             `json:"status_codes,omitempty"`
	UserIDs         []string          `json:"user_ids,omitempty"`
	Tags            map[string]string `json:"tags,omitempty"`

	// Performance filtering
	MinDuration    int64   `json:"min_duration,omitempty"`
	MaxDuration    int64   `json:"max_duration,omitempty"`
	MinCPUUsage    float64 `json:"min_cpu_usage,omitempty"`
	MinMemoryUsage uint64  `json:"min_memory_usage,omitempty"`
}

// HandleWebSocket handles WebSocket connections. Of the browsers it accepts only
// pages of the same origin, use WithOriginPatterns to let others in.
func HandleWebSocket(c *gin.Context) {
	serveWebSocket(c, nil)
}

func serveWebSocket(c *gin.Context, originPatterns []string) {
	conn, err := websocket.Accept(c.Writer, c.Request, &websocket.AcceptOptions{
		OriginPatterns: originPatterns,
	})
	if err != nil {
		log.Printf("WebSocket upgrade error: %v", err)
		return
	}

	wsConn := newWSConnection(conn, c.GetHeader("User-Agent"), c.ClientIP())
	if hub := GetMonitorHub(); hub != nil {
		hub.wsConnections.Store(wsConn.ID, wsConn)
	}

	go wsConn.writeLoop()
	go wsConn.pingLoop(wsPingInterval, wsPongTimeout)
	go wsConn.readLoop()

	log.Printf("WebSocket connection established: %s", wsConn.ID)
}

func newWSConnection(conn *websocket.Conn, userAgent, clientIP string) *WSConnection {
	conn.SetReadLimit(wsReadLimit)
	now := time.Now()
	return &WSConnection{
		ID:        uuid.New().String(),
		Conn:      conn,
		Send:      make(chan WSMessage, 256),
		Filters:   &WSFilter{},
		CreatedAt: now,
		LastPing:  now,
		UserAgent: userAgent,
		ClientIP:  clientIP,
		done:      make(chan struct{}),
	}
}

// logPanic is deferred by everything that runs in a goroutine of the monitor,
// where a panic would end the application it observes.
func logPanic(where string) {
	if r := recover(); r != nil {
		log.Printf("Panic in the WebSocket %s: %v\n%s", where, r, debug.Stack())
	}
}

// readLoop handles client messages. It also has to run for pings to be answered.
func (ws *WSConnection) readLoop() {
	defer ws.close()
	defer logPanic("read loop")

	for {
		_, message, err := ws.Conn.Read(context.Background())
		if err != nil {
			switch websocket.CloseStatus(err) {
			case -1, websocket.StatusNormalClosure, websocket.StatusGoingAway, websocket.StatusNoStatusRcvd:
			default:
				log.Printf("WebSocket read error: %v", err)
			}
			return
		}

		var msg WSMessage
		if err := json.Unmarshal(message, &msg); err != nil {
			log.Printf("WebSocket message unmarshal error: %v", err)
			continue
		}

		ws.handleMessage(msg)
	}
}

// writeLoop sends the queued messages
func (ws *WSConnection) writeLoop() {
	defer ws.close()
	defer logPanic("write loop")

	for {
		select {
		case <-ws.done:
			return
		case message := <-ws.Send:
			if err := ws.write(message); err != nil {
				log.Printf("WebSocket write error: %v", err)
				return
			}
		}
	}
}

func (ws *WSConnection) write(message WSMessage) error {
	ctx, cancel := context.WithTimeout(context.Background(), wsWriteTimeout)
	defer cancel()
	return wsjson.Write(ctx, ws.Conn, message)
}

// pingLoop closes the connection once the client stops answering
func (ws *WSConnection) pingLoop(interval, timeout time.Duration) {
	defer ws.close()
	defer logPanic("ping loop")

	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ws.done:
			return
		case <-ticker.C:
			if err := ws.ping(timeout); err != nil {
				return
			}
		}
	}
}

func (ws *WSConnection) ping(timeout time.Duration) error {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	if err := ws.Conn.Ping(ctx); err != nil {
		return err
	}

	ws.mutex.Lock()
	defer ws.mutex.Unlock()
	ws.LastPing = time.Now()
	return nil
}

// handleMessage handles client messages
func (ws *WSConnection) handleMessage(msg WSMessage) {
	switch msg.Type {
	case "subscribe":
		if filterData, ok := msg.Data.(map[string]any); ok {
			ws.updateFilters(filterData)
		}
	case "unsubscribe":
		ws.mutex.Lock()
		ws.Filters = &WSFilter{}
		ws.mutex.Unlock()
	case "ping":
		ws.sendMessage(WSMessage{
			Type:      "pong",
			Data:      "pong",
			Timestamp: time.Now().Unix(),
		})
	case "get_stats":
		if hub := GetMonitorHub(); hub != nil {
			ws.sendMessage(WSMessage{
				Type:      "stats",
				Data:      hub.GetCurrentStats(),
				Timestamp: time.Now().Unix(),
			})
		}
	}
}

// updateFilters updates filter settings
func (ws *WSConnection) updateFilters(data map[string]any) {
	ws.mutex.Lock()
	defer ws.mutex.Unlock()

	if subscribeGoroutines, ok := data["subscribe_goroutines"].(bool); ok {
		ws.Filters.SubscribeGoroutines = subscribeGoroutines
	}
	if subscribeRequests, ok := data["subscribe_requests"].(bool); ok {
		ws.Filters.SubscribeRequests = subscribeRequests
	}
	if subscribeStats, ok := data["subscribe_stats"].(bool); ok {
		ws.Filters.SubscribeStats = subscribeStats
	}
	if subscribeSystem, ok := data["subscribe_system"].(bool); ok {
		ws.Filters.SubscribeSystem = subscribeSystem
	}

	// Update other filter conditions...
	log.Printf("WebSocket filters updated for connection: %s", ws.ID)
}

// filters returns a copy of the current filters
func (ws *WSConnection) filters() WSFilter {
	ws.mutex.Lock()
	defer ws.mutex.Unlock()
	return *ws.Filters
}

// sendMessage queues a message. A client too slow to drain its queue is
// disconnected.
func (ws *WSConnection) sendMessage(msg WSMessage) {
	select {
	case ws.Send <- msg:
	default:
		ws.close()
	}
}

// close closes the connection (safe for concurrent calls)
func (ws *WSConnection) close() {
	ws.closeOnce.Do(func() {
		if hub := GetMonitorHub(); hub != nil {
			hub.wsConnections.Delete(ws.ID)
		}

		close(ws.done)
		// The closing handshake waits for the client, a broadcast must not.
		go func() { _ = ws.Conn.Close(websocket.StatusNormalClosure, "") }()
		log.Printf("WebSocket connection closed: %s", ws.ID)
	})
}

// Monitor hub real-time service methods
func (mh *MonitorHub) startRealtimeService() {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()

	for range ticker.C {
		mh.broadcastStats()
	}
}

// broadcast sends data to the connections whose filters want it
func (mh *MonitorHub) broadcast(messageType string, data any, wants func(filter *WSFilter) bool) {
	defer logPanic("broadcast")

	var message *WSMessage

	mh.wsConnections.Range(func(_, value any) bool {
		wsConn, ok := value.(*WSConnection)
		if !ok {
			return true
		}
		if filter := wsConn.filters(); !wants(&filter) {
			return true
		}

		if message == nil {
			// Encoded here and not when it is written: by then the trace may
			// be changing again.
			encoded, err := json.Marshal(data)
			if err != nil {
				log.Printf("WebSocket message marshal error: %v", err)
				return false
			}
			message = &WSMessage{
				Type:      messageType,
				Data:      json.RawMessage(encoded),
				Timestamp: time.Now().Unix(),
			}
		}
		wsConn.sendMessage(*message)
		return true
	})
}

// broadcastStats broadcasts statistics information
func (mh *MonitorHub) broadcastStats() {
	defer logPanic("broadcast")

	mh.broadcast("stats_update", mh.GetCurrentStats(), func(filter *WSFilter) bool {
		return filter.SubscribeStats
	})
}

// BroadcastGoroutineUpdate broadcasts goroutine updates
func (mh *MonitorHub) BroadcastGoroutineUpdate(trace *EnhancedGoroutineTrace) {
	mh.broadcast("goroutine_update", trace, func(filter *WSFilter) bool {
		return filter.SubscribeGoroutines && mh.matchesGoroutineFilter(trace, filter)
	})
}

// BroadcastRequestUpdate broadcasts request updates
func (mh *MonitorHub) BroadcastRequestUpdate(trace *RequestTrace) {
	mh.broadcast("request_update", trace, func(filter *WSFilter) bool {
		return filter.SubscribeRequests && mh.matchesRequestFilter(trace, filter)
	})
}

// matchesGoroutineFilter checks if goroutine matches filter
func (mh *MonitorHub) matchesGoroutineFilter(trace *EnhancedGoroutineTrace, filter *WSFilter) bool {
	if len(filter.GoroutineStatus) > 0 && !slices.Contains(filter.GoroutineStatus, trace.Status) {
		return false
	}
	for key, value := range filter.Tags {
		if traceValue, exists := trace.Tags[key]; !exists || traceValue != value {
			return false
		}
	}
	if filter.MinCPUUsage > 0 && trace.CPUUsage < filter.MinCPUUsage {
		return false
	}
	return filter.MinMemoryUsage == 0 || trace.MemoryUsage >= filter.MinMemoryUsage
}

// matchesRequestFilter checks if request matches filter
func (mh *MonitorHub) matchesRequestFilter(trace *RequestTrace, filter *WSFilter) bool {
	if len(filter.RequestMethods) > 0 && !slices.Contains(filter.RequestMethods, trace.ReqMethod) {
		return false
	}
	if len(filter.StatusCodes) > 0 && !slices.ContainsFunc(filter.StatusCodes, func(code int) bool {
		return trace.RespStatusCode == strconv.Itoa(code)
	}) {
		return false
	}
	if len(filter.UserIDs) > 0 && !slices.Contains(filter.UserIDs, trace.UserID) {
		return false
	}
	if filter.MinDuration > 0 && trace.Duration < filter.MinDuration {
		return false
	}
	return filter.MaxDuration <= 0 || trace.Duration <= filter.MaxDuration
}
