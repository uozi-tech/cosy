package logger

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"runtime/pprof"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

// auditOf serves one request behind AuditMiddleware(handler) and returns the
// response and the record the debug monitor received.
func auditOf(t *testing.T, handler func(*gin.Context, map[string]string), req *http.Request, route ...gin.HandlerFunc) (*httptest.ResponseRecorder, map[string]string) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	settleAudits(t)
	records := make(chan map[string]string, 1)
	previous := GetMonitorReporter()
	SetMonitorReporter(func(_ string, logMap map[string]string) { records <- logMap })
	defer func() { settleAudits(t); SetMonitorReporter(previous) }()

	router := gin.New()
	router.Use(gin.CustomRecoveryWithWriter(io.Discard, func(c *gin.Context, _ any) {
		c.AbortWithStatus(http.StatusInternalServerError)
	}))
	router.Use(AuditMiddleware(handler))
	router.Any("/route/:id", route...)
	resp := httptest.NewRecorder()
	router.ServeHTTP(resp, req)
	select {
	case record := <-records:
		return resp, record
	case <-time.After(2 * time.Second):
		t.Fatal("no audit record")
		return nil, nil
	}
}

func keepRecord(*gin.Context, map[string]string) {}

func echo(c *gin.Context) {
	body, _ := io.ReadAll(c.Request.Body)
	c.Data(http.StatusOK, "application/json", body)
}

func TestAuditWithoutLogMapHandler(t *testing.T) {
	_, record := auditOf(t, nil, httptest.NewRequest(http.MethodGet, "/route/1", nil), echo)
	if record["req_url"] != "/route/1" || record["resp_status_code"] != "200" {
		t.Fatalf("%v", record)
	}
}

func TestAuditRecordsARequestThatPanics(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/route/1", strings.NewReader(`{"a":1}`))
	resp, record := auditOf(t, keepRecord, req, func(c *gin.Context) {
		_, _ = io.ReadAll(c.Request.Body)
		panic("boom")
	})
	if resp.Code != http.StatusInternalServerError {
		t.Errorf("the recovery middleware answered %d", resp.Code)
	}
	if record["resp_status_code"] != "500" || record["req_body"] != `{"a":1}` || record["resp_body"] == "" {
		t.Errorf("status %q, request %q, response %q", record["resp_status_code"], record["req_body"], record["resp_body"])
	}
}

func TestAuditSurvivesItsConsumers(t *testing.T) {
	_, srv := captureRemotes(t)
	configureRemotes(t, srv, false, false)
	destination := &recordingDestination{}
	RegisterDestination(KindAudit, destination)

	req := httptest.NewRequest(http.MethodPost, "/route/1", strings.NewReader(`{"id_number":"A123"}`))
	_, record := auditOf(t, func(*gin.Context, map[string]string) { panic("handler") }, req, echo)
	if record["req_url"] != "/route/1" || record["resp_status_code"] != "200" {
		t.Errorf("%v", record)
	}
	// The handler may have been on its way to hide this.
	if strings.Contains(fmt.Sprint(record), "A123") {
		t.Errorf("bodies sent although the handler did not finish: %v", record)
	}

	SetMonitorReporter(func(string, map[string]string) { panic("monitor") })
	defer SetMonitorReporter(nil)
	router := gin.New()
	router.Use(AuditMiddleware(keepRecord))
	router.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/x", nil))
	settleAudits(t)
	destination.mu.Lock()
	defer destination.mu.Unlock()
	if len(destination.lines) != 2 {
		t.Errorf("%d records reached the destination, want 2", len(destination.lines))
	}
}

// Two headers used to be enough to keep both bodies out of the record.
func TestAuditOfARequestThatOnlyClaimsToBeAWebSocket(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/route/1", strings.NewReader(`{"a":1}`))
	req.Header.Set("Connection", "upgrade")
	req.Header.Set("Upgrade", "websocket")
	_, record := auditOf(t, keepRecord, req, echo)
	if record["req_body"] != `{"a":1}` || record["resp_body"] != `{"a":1}` {
		t.Errorf("request %q, response %q", record["req_body"], record["resp_body"])
	}
}

type hijackableRecorder struct{ *httptest.ResponseRecorder }

func (hijackableRecorder) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	return nil, nil, errors.New("test connection")
}

func TestAuditOfAWebSocket(t *testing.T) {
	for _, connection := range []string{"Upgrade", "keep-alive, Upgrade"} {
		settleAudits(t)
		records := make(chan map[string]string, 1)
		SetMonitorReporter(func(_ string, logMap map[string]string) { records <- logMap })
		router := gin.New()
		router.Use(AuditMiddleware(keepRecord))
		router.GET("/ws", func(c *gin.Context) {
			_, _, _ = c.Writer.Hijack()
		})
		req := httptest.NewRequest(http.MethodGet, "/ws", nil)
		req.Header.Set("Connection", connection)
		req.Header.Set("Upgrade", "websocket")
		router.ServeHTTP(hijackableRecorder{httptest.NewRecorder()}, req)
		settleAudits(t)
		SetMonitorReporter(nil)
		record := <-records
		if record["is_websocket"] != "true" || record["resp_body"] != "[WebSocket Connection Established]" {
			t.Errorf("Connection %q: is_websocket %q, response %q", connection, record["is_websocket"], record["resp_body"])
		}
	}
}

func TestAuditMarksWhatItLeavesOut(t *testing.T) {
	long := `["` + strings.Repeat("中", maxAuditBodyBufferSize)
	_, record := auditOf(t, keepRecord, httptest.NewRequest(http.MethodPost, "/route/1", strings.NewReader(long)), echo)
	for _, field := range []string{"req_body", "resp_body"} {
		body, marked := strings.CutSuffix(record[field], " [truncated]")
		if !marked || strings.TrimLeft(body, `["中`) != "" {
			t.Errorf("%s ends with %q", field, tail(record[field]))
		}
	}

	// The size is that of the whole body, read by the handler or not.
	req := httptest.NewRequest(http.MethodPost, "/route/1", strings.NewReader("data"))
	req.Header.Set("Content-Type", "application/octet-stream")
	_, record = auditOf(t, keepRecord, req, func(c *gin.Context) { c.Status(http.StatusNoContent) })
	if record["req_body"] != "[body skipped: application/octet-stream, 4 bytes]" {
		t.Errorf("request body %q", record["req_body"])
	}

	var packed bytes.Buffer
	zw := gzip.NewWriter(&packed)
	_, _ = zw.Write([]byte(`{"password":"hunter2"}`))
	_ = zw.Close()
	want := fmt.Sprintf("[body skipped: application/json, Content-Encoding gzip, %d bytes]", packed.Len())
	req = httptest.NewRequest(http.MethodPost, "/route/1", &packed)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Content-Encoding", "gzip")
	_, record = auditOf(t, keepRecord, req, func(c *gin.Context) {
		c.Header("Content-Encoding", "gzip")
		echo(c)
	})
	for _, field := range []string{"req_body", "resp_body"} {
		if record[field] != want {
			t.Errorf("%s of a compressed body: %q", field, record[field])
		}
	}

	// A compressing middleware outside the audit sets the header, but what
	// passes the audit is still plain.
	_, record = auditOf(t, keepRecord, httptest.NewRequest(http.MethodGet, "/route/1", nil), func(c *gin.Context) {
		c.Header("Content-Encoding", "gzip")
		c.JSON(http.StatusOK, "plain")
	})
	if record["resp_body"] != `"plain"` {
		t.Errorf("plain response: %q", record["resp_body"])
	}
}

func TestAuditCapturesWriteString(t *testing.T) {
	_, record := auditOf(t, keepRecord, httptest.NewRequest(http.MethodGet, "/route/1", nil), func(c *gin.Context) {
		_, _ = io.WriteString(c.Writer, `{"written":"as a string"}`)
	})
	if record["resp_body"] != `{"written":"as a string"}` {
		t.Errorf("response body %q", record["resp_body"])
	}
}

// Run with -race: middleware around the audit may go on changing headers
// while the record is being built.
func TestAuditHasItsOwnHeaders(t *testing.T) {
	settleAudits(t)
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(func(c *gin.Context) {
		c.Next()
		for i := range 100 {
			c.Request.Header.Set(fmt.Sprintf("X-Req-%d", i), "late")
			c.Writer.Header().Set(fmt.Sprintf("X-Resp-%d", i), "late")
		}
	})
	records := make(chan string, 50)
	router.Use(AuditMiddleware(func(c *gin.Context, logMap map[string]string) {
		records <- logMap["req_header"] + logMap["resp_header"] + c.GetHeader("X-Req-99")
	}))
	router.GET("/", func(c *gin.Context) { c.Status(http.StatusNoContent) })
	for range cap(records) {
		router.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil))
	}
	settleAudits(t)
	close(records)
	for record := range records {
		if strings.Contains(record, "late") {
			t.Fatalf("a header set after the audit is in its record: %s", record)
		}
	}
}

func TestProfileLabelsCarryTheRouteOnly(t *testing.T) {
	var label string
	_, record := auditOf(t, keepRecord, httptest.NewRequest(http.MethodGet, "/route/42?ticket=s3cret", nil), func(c *gin.Context) {
		label, _ = pprof.Label(c.Request.Context(), "path")
	})
	if label != "/route/:id" {
		t.Errorf("path label %q", label)
	}
	if strings.Contains(record["call_stack"], "s3cret") {
		t.Errorf("the query is in the stack: %.300s", record["call_stack"])
	}
}

func decodeHeader(t *testing.T, raw string) http.Header {
	t.Helper()
	var h http.Header
	if err := json.Unmarshal([]byte(raw), &h); err != nil {
		t.Fatalf("%q: %v", raw, err)
	}
	return h
}
