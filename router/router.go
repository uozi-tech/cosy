package router

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/uozi-tech/cosy/logger"
	"github.com/uozi-tech/cosy/settings"
)

var r *gin.Engine

// Init initializes the router, expose this function to be able to reset the testing router
func Init() {
	r = gin.New()

	if err := r.SetTrustedProxies(trustedProxies()); err != nil {
		logger.Fatalf("invalid TrustedProxies in the server settings: %v", err)
	}

	r.Use(recovery())

	r.Use(warnUntrustedProxy(r))

	r.Use(limitRequestBody())

	r.Use(gin.Logger())

	r.NoRoute(func(c *gin.Context) {
		c.JSON(http.StatusNotFound, gin.H{
			"message": "not found",
		})
	})
}

func GetEngine() *gin.Engine {
	return r
}

// trustedProxies returns the configured proxies without the blanks that a
// comma-separated environment variable can leave.
func trustedProxies() []string {
	var proxies []string
	for _, proxy := range settings.ServerSettings.TrustedProxies {
		if proxy = strings.TrimSpace(proxy); proxy != "" {
			proxies = append(proxies, proxy)
		}
	}
	return proxies
}
