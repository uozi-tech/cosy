package router

import (
	"fmt"
	"net/http"
	"net/netip"
	"runtime"
	"strings"
	"sync/atomic"

	"github.com/gin-gonic/gin"
	"github.com/uozi-tech/cosy/logger"
	"github.com/uozi-tech/cosy/settings"
)

func recovery() gin.HandlerFunc {
	return func(c *gin.Context) {
		defer func() {
			if recovered := recover(); recovered != nil {
				s := logger.NewSessionLogger(c)
				buf := make([]byte, 1024)
				runtime.Stack(buf, false)
				s.Errorf("%v\n%s", recovered, buf)
				logger.LogPanicWithContext(c, recovered)
				c.AbortWithStatusJSON(http.StatusInternalServerError, gin.H{
					"message": fmt.Sprint(recovered),
				})
			}
		}()

		c.Next()
	}
}

// warnUntrustedProxy logs the first request with a client address that
// ClientIP() does not use. For a server behind a reverse proxy that is the only
// sign that TrustedProxies is missing: every client has the proxy's address.
func warnUntrustedProxy(engine *gin.Engine) gin.HandlerFunc {
	var warned atomic.Bool
	return func(c *gin.Context) {
		if !warned.Load() {
			for _, name := range engine.RemoteIPHeaders {
				value, peer := c.GetHeader(name), c.RemoteIP()
				client, err := netip.ParseAddr(strings.TrimSpace(value[strings.LastIndexByte(value, ',')+1:]))
				if err == nil && client.String() != peer && c.ClientIP() == peer && warned.CompareAndSwap(false, true) {
					logger.Warnf("Ignoring the %s header of %s, so ClientIP() is the address of that peer. "+
						"If it is your reverse proxy, add it to TrustedProxies in the server settings. "+
						"This is logged only once.", name, peer)
				}
			}
		}
		c.Next()
	}
}

// limitRequestBody caps every request body at settings.ServerSettings.PayloadLimit()
// (F2): the limit is enforced for all routes, not only the CRUD pipeline, so a
// handler calling c.ShouldBindJSON or c.GetRawData is bounded too. A negative
// limit disables the cap.
func limitRequestBody() gin.HandlerFunc {
	return func(c *gin.Context) {
		if limit := settings.ServerSettings.PayloadLimit(); limit >= 0 && c.Request != nil && c.Request.Body != nil {
			c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, limit)
		}
		c.Next()
	}
}
