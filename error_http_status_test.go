package cosy

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func respondWith(t *testing.T, err error) *httptest.ResponseRecorder {
	t.Helper()
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/", nil)
	ErrHandler(c, err)
	return w
}

func TestErrHandlerHTTPStatus(t *testing.T) {
	scope := NewErrorScope("article")
	notFound := WithHTTPStatus(scope.New(4061, "Article not found"), http.StatusNotFound)

	tests := []struct {
		name string
		err  error
		want int
	}{
		{"cosy errors default to 500", scope.New(4062, "x"), http.StatusInternalServerError},
		{"unscoped errors default to 500", NewError(4001, "x"), http.StatusInternalServerError},
		{"declared status", notFound, http.StatusNotFound},
		{"declared status through a wrapped error", fmt.Errorf("load: %w", notFound), http.StatusNotFound},
		{"declared status survives WrapErrorWithParams", WrapErrorWithParams(WithHTTPStatus(scope.NewWithParams(4063, "{0}"), http.StatusConflict), "p"), http.StatusConflict},
		{"5xx status", WithHTTPStatus(NewError(5031, "busy"), http.StatusServiceUnavailable), http.StatusServiceUnavailable},
		{"status below 400 is ignored", WithHTTPStatus(NewError(1, "x"), http.StatusOK), http.StatusInternalServerError},
		{"status above 599 is ignored", WithHTTPStatus(NewError(1, "x"), 600), http.StatusInternalServerError},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, respondWith(t, tt.err).Code)
		})
	}

	t.Run("body is unchanged", func(t *testing.T) {
		w := respondWith(t, WithHTTPStatus(scope.NewWithParams(4064, "Article {0} not found", "7"), http.StatusNotFound))
		var body map[string]any
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
		assert.Equal(t, map[string]any{
			"scope":   "article",
			"code":    float64(4064),
			"message": "Article {0} not found",
			"params":  []any{"7"},
		}, body)
	})
}

func TestWithHTTPStatus(t *testing.T) {
	base := NewErrorScope("s").New(4001, "base")
	declared := WithHTTPStatus(base, http.StatusBadRequest)

	assert.Equal(t, 0, base.(*Error).HTTPStatus, "the original error is not modified")
	assert.Equal(t, http.StatusBadRequest, declared.(*Error).HTTPStatus)
	assert.Equal(t, "base", declared.Error())

	plain := errors.New("plain")
	assert.Same(t, plain, WithHTTPStatus(plain, http.StatusBadRequest), "non cosy errors are returned unchanged")
}

func TestWrapErrorWithParamsDoesNotShareParams(t *testing.T) {
	base := NewErrorWithParams(1, "{0} {1}", "a").(*Error)
	base.Params = append(make([]string, 0, 4), base.Params...) // spare capacity used to be shared
	first := WrapErrorWithParams(base, "b").(*Error)
	second := WrapErrorWithParams(base, "c").(*Error)
	assert.Equal(t, []string{"a", "b"}, first.Params)
	assert.Equal(t, []string{"a", "c"}, second.Params)
	assert.Equal(t, []string{"a"}, base.Params)
}
