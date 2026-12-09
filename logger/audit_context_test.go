package logger

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

// The audit runs after the response, when gin may already serve the next
// request with the same *gin.Context: what the handler sees must belong to
// the request it audits.
func TestAuditSeesItsOwnRequestAfterTheContextIsReused(t *testing.T) {
	gin.SetMode(gin.TestMode)
	type seen struct{ url, key string }
	got := make(chan seen, 64)
	r := gin.New()
	r.Use(AuditMiddleware(func(c *gin.Context, logMap map[string]string) {
		v, _ := c.Get("tag")
		got <- seen{url: logMap["req_url"], key: fmt.Sprint(v)}
	}))
	r.GET("/t", func(c *gin.Context) {
		c.Set("tag", c.Query("n"))
		c.String(http.StatusOK, "ok")
	})

	// The goroutines go on after the handler (to SLS and the destinations);
	// let them end before the next test changes those settings.
	t.Cleanup(func() {
		if !waitForAudits(5 * time.Second) {
			t.Error("audit goroutines still running")
		}
	})

	const n = 40
	for i := 0; i < n; i++ {
		r.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, fmt.Sprintf("/t?n=%d", i), nil))
	}
	for i := 0; i < n; i++ {
		select {
		case s := <-got:
			u, err := url.Parse(s.url)
			if err != nil {
				t.Fatal(err)
			}
			if want := u.Query().Get("n"); s.key != want {
				t.Fatalf("audit of %s read tag %q from another request", s.url, s.key)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("only %d of %d audits arrived", i, n)
		}
	}
}
