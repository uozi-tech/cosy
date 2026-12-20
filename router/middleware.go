package router

import (
	"fmt"
	"net/http"
	"net/netip"
	"runtime/debug"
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
				s.Errorf("%v\n%s", recovered, debug.Stack())
				logger.LogPanicWithContext(c, recovered)

				// A panic can quote anything, e.g. an SQL error, so clients only
				// get to see it outside of release mode, as with errorResp.
				message := "Server Error"
				if settings.ServerSettings.RunMode != gin.ReleaseMode {
					message = fmt.Sprint(recovered)
				}
				c.AbortWithStatusJSON(http.StatusInternalServerError, gin.H{
					"message": message,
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
