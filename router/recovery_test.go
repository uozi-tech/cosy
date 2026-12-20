package router

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/uozi-tech/cosy/settings"
)

func TestRecoveryHandlesNonErrorPanicAndKeepsServing(t *testing.T) {
	gin.SetMode(gin.TestMode)
	useServerSettings(t, func(s *settings.Server) { s.RunMode = gin.DebugMode })
	Init()

	GetEngine().GET("/panic", func(*gin.Context) {
		panic("boom")
	})
	GetEngine().GET("/healthy", func(c *gin.Context) {
		c.Status(http.StatusNoContent)
	})

	panicResponse := httptest.NewRecorder()
	GetEngine().ServeHTTP(panicResponse, httptest.NewRequest(http.MethodGet, "/panic", nil))
	require.Equal(t, http.StatusInternalServerError, panicResponse.Code)
	require.JSONEq(t, `{"message":"boom"}`, panicResponse.Body.String())

	healthyResponse := httptest.NewRecorder()
	GetEngine().ServeHTTP(healthyResponse, httptest.NewRequest(http.MethodGet, "/healthy", nil))
	require.Equal(t, http.StatusNoContent, healthyResponse.Code)
}

func panicDeep(depth int) {
	if depth == 0 {
		panic("dial tcp db.internal:5432: password authentication failed")
	}
	panicDeep(depth - 1)
}

func TestRecoveryInReleaseModeLogsButDoesNotShowThePanic(t *testing.T) {
	gin.SetMode(gin.TestMode)
	useServerSettings(t, func(s *settings.Server) { s.RunMode = gin.ReleaseMode })
	logged := captureErrorLog(t)
	Init()
	GetEngine().GET("/panic", func(*gin.Context) { panicDeep(30) })

	response := httptest.NewRecorder()
	GetEngine().ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/panic", nil))
	require.Equal(t, http.StatusInternalServerError, response.Code)
	require.JSONEq(t, `{"message":"Server Error"}`, response.Body.String())

	output := logged()
	require.Contains(t, output, "password authentication failed")
	require.Contains(t, output, "ServeHTTP", "the stack must reach down to the caller of the handler")
	require.NotContains(t, output, "\x00")
}
