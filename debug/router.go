package debug

import (
	"github.com/gin-contrib/pprof"
	"github.com/gin-gonic/gin"
	"github.com/uozi-tech/cosy/logger"
)

// RouterOption changes what InitRouter registers
type RouterOption func(*routerOptions)

type routerOptions struct {
	releaseMode    bool
	originPatterns []string
}

// WithReleaseMode registers the debug routes in release mode as well. They show
// recorded requests with their headers and bodies, stacks and pprof profiles,
// so the group has to authenticate its callers.
func WithReleaseMode() RouterOption {
	return func(o *routerOptions) {
		o.releaseMode = true
	}
}

// WithOriginPatterns lets pages of other origins connect to the WebSocket, for
// example "admin.example.com" or "https://*.example.com". The syntax is the one
// of websocket.AcceptOptions.OriginPatterns. The own origin is always allowed.
func WithOriginPatterns(patterns ...string) RouterOption {
	return func(o *routerOptions) {
		o.originPatterns = append(o.originPatterns, patterns...)
	}
}

// InitRouter registers debug handlers to the specified router group and starts
// collecting the data they show. In release mode it does neither, unless
// WithReleaseMode is given.
// Business layer can add custom authentication middleware before registration
func InitRouter(group *gin.RouterGroup, opts ...RouterOption) {
	var options routerOptions
	for _, opt := range opts {
		opt(&options)
	}
	if gin.Mode() == gin.ReleaseMode && !options.releaseMode {
		logger.Info("Debug routes are off in release mode, use debug.WithReleaseMode() to register them")
		return
	}

	AutoInit()

	g := group.Group("/debug", logger.SkipAuditMiddleware()) // Skip audit logging for all debug routes
	{
		// === API Endpoints ===
		// System information
		g.GET("/system", handleSystemInfo)

		// Heap profiling
		g.GET("/heap", handleHeapProfile)

		// Goroutine monitoring
		g.GET("/goroutines", handleGoroutines)
		g.GET("/goroutine/:id", handleGoroutineDetail)
		g.GET("/goroutines/history", handleGoroutineHistory)
		g.GET("/goroutines/active", handleActiveGoroutines)

		// Request monitoring
		g.GET("/requests", handleRequests)
		g.GET("/request/:id", handleRequestDetail)
		g.GET("/requests/history", handleRequestHistory)
		g.GET("/requests/active", handleActiveRequests)
		g.POST("/requests/search", handleRequestSearch)

		// Real-time monitoring
		g.GET("/ws", func(c *gin.Context) {
			serveWebSocket(c, options.originPatterns)
		})
		g.GET("/stats", handleMonitorStats)
		g.GET("/connections", handleWSConnections)

		// Combined monitoring (goroutines + requests)
		g.GET("/monitor", handleUnifiedMonitor)

		// Register pprof routes using gin-contrib/pprof
		pprof.RouteRegister(g, "/pprof")

		// === Static UI files
		g.GET("/ui/*filepath", handleStaticFiles)
	}
}
