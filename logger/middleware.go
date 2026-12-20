package logger

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"runtime/debug"
	"runtime/pprof"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"
	"uuid"

	"github.com/gin-gonic/gin"
	"github.com/spf13/cast"
	"github.com/uozi-tech/cosy/settings"
	"github.com/uozi-tech/cosy/sls"
)

const (
	CosyLogBufferKey       = "cosy_log_buffer"
	CosyRequestIDKey       = "cosy_request_id"
	CosySkipAuditKey       = "cosy_skip_audit"
	CosySkipAuditBodyKey   = "cosy_skip_audit_body"
	maxAuditBodyBufferSize = 64 * 1024
	// CosySessionLoggerKey is the key for storing the session logger in a gin.Context
	CosySessionLoggerKey = "cosy_session_logger"
)

type cosySessionLoggerCtxKey struct{}
type cosyLogBufferCtxKey struct{}

// CosySessionLoggerCtxKey is the key for storing the session logger in a context.Context
var CosySessionLoggerCtxKey = cosySessionLoggerCtxKey{}

// CosyLogBufferCtxKey is the key for storing the request log buffer in a context.Context
var CosyLogBufferCtxKey = cosyLogBufferCtxKey{}

// MonitorReporter function type for reporting to MonitorHub
type MonitorReporter func(requestID string, logMap map[string]string)

var globalMonitorReporter MonitorReporter

// auditsInFlight counts audit goroutines still building or sending their
// record. The goroutine runs after the response is written, so a server
// drained for shutdown can still have some when logger.Sync runs.
var auditsInFlight atomic.Int64

// waitForAudits waits until no audit goroutine is running or the timeout
// passes, and reports which.
func waitForAudits(timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for auditsInFlight.Load() > 0 {
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(5 * time.Millisecond)
	}
	return true
}

// SetMonitorReporter sets the global monitor reporter function
func SetMonitorReporter(reporter MonitorReporter) {
	globalMonitorReporter = reporter
}

// GetMonitorReporter gets the global monitor reporter function
func GetMonitorReporter() MonitorReporter {
	return globalMonitorReporter
}

type responseWriter struct {
	gin.ResponseWriter
	body     *limitedBuffer
	hijacked bool
}

func (w *responseWriter) Write(b []byte) (int, error) {
	_, _ = w.body.Write(b)
	return w.ResponseWriter.Write(b)
}

func (w *responseWriter) WriteString(s string) (int, error) {
	_, _ = w.body.Write([]byte(s))
	return w.ResponseWriter.WriteString(s)
}

func (w *responseWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	w.hijacked = true
	return w.ResponseWriter.Hijack()
}

// Unwrap lets http.ResponseController reach the connection.
func (w *responseWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

// isWebSocketUpgrade checks if the request is a WebSocket upgrade request
func isWebSocketUpgrade(c *gin.Context) bool {
	return strings.Contains(strings.ToLower(c.GetHeader("Connection")), "upgrade") &&
		strings.ToLower(c.GetHeader("Upgrade")) == "websocket"
}

// limitedBuffer is an io.Writer that stores up to max bytes in memory and
// counts the rest.
type limitedBuffer struct {
	buf  bytes.Buffer
	max  int
	size int64
}

func newLimitedBuffer(max int) *limitedBuffer {
	lb := &limitedBuffer{max: max}
	return lb
}

func (l *limitedBuffer) Write(p []byte) (int, error) {
	l.size += int64(len(p))
	_, _ = l.buf.Write(p[:min(len(p), l.max-l.buf.Len())])
	return len(p), nil
}

func (l *limitedBuffer) truncated() bool {
	return l.size > int64(l.buf.Len())
}

func (l *limitedBuffer) String() string {
	return l.buf.String()
}

// teeReadCloser wraps a ReadCloser and tees its reads into w.
type teeReadCloser struct {
	rc  io.ReadCloser
	tee io.Reader
}

func newTeeReadCloser(rc io.ReadCloser, w io.Writer) io.ReadCloser {
	return &teeReadCloser{rc: rc, tee: io.TeeReader(rc, w)}
}

func (t *teeReadCloser) Read(p []byte) (int, error) {
	return t.tee.Read(p)
}

func (t *teeReadCloser) Close() error {
	return t.rc.Close()
}

// auditBody is a captured body, or a note in its place.
type auditBody struct {
	text, contentType, encoding string
	size                        int64
	truncated                   bool
	note                        string
}

func newAuditBody(buf *limitedBuffer, header http.Header) auditBody {
	body := auditBody{
		text:        buf.String(),
		contentType: header.Get("Content-Type"),
		encoding:    header.Get("Content-Encoding"),
		size:        buf.size,
		truncated:   buf.truncated(),
	}
	if body.truncated {
		body.text = trimCutRune(body.text)
	}
	return body
}

// record returns what the audit record says of the body: its masked text, or
// its type and size if nothing could be masked in it reliably.
func (b auditBody) record(m *auditMask) string {
	if b.note != "" || b.size == 0 {
		return b.note
	}
	mediaType, _, err := mime.ParseMediaType(b.contentType)
	description := mediaType
	switch {
	case b.contentType == "":
		description = "no Content-Type"
	case mediaType == "":
		return fmt.Sprintf("[body skipped: invalid Content-Type (%v), %d bytes]", err, b.size)
	}

	// The header alone does not tell whether the text is compressed: a
	// compressing middleware outside the audit sets it as well.
	if b.encoding != "" && !utf8.ValidString(b.text) {
		return fmt.Sprintf("[body skipped: %s, Content-Encoding %s, %d bytes]", description, b.encoding, b.size)
	}
	masked, ok := m.body(b.text, mediaType)
	if !ok {
		if isMaskable(mediaType) {
			description = "malformed " + description
		}
		return fmt.Sprintf("[body skipped: %s, %d bytes]", description, b.size)
	}
	if b.truncated {
		masked += " [truncated]"
	}
	return masked
}

// trimCutRune removes a character the size limit has cut in half.
func trimCutRune(s string) string {
	for i := len(s) - 1; i >= max(0, len(s)-utf8.UTFMax); i-- {
		if utf8.RuneStart(s[i]) {
			if !utf8.FullRuneInString(s[i:]) {
				return s[:i]
			}
			break
		}
	}
	return s
}

// SkipAuditMiddleware marks the request to skip audit logging
func SkipAuditMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Set(CosySkipAuditKey, true)
		c.Next()
	}
}

// SkipAuditBodyMiddleware keeps the request and response bodies of a route out
// of its audit records; everything else is still recorded.
func SkipAuditBodyMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Set(CosySkipAuditBodyKey, true)
		c.Next()
	}
}

// AuditMiddleware records every request. Credentials are masked by the
// AuditMaskRules before logMapHandler, which may be nil, sees the record and
// can change it; the result goes to the monitor, the audit destinations and
// SLS.
func AuditMiddleware(logMapHandler func(*gin.Context, map[string]string)) gin.HandlerFunc {
	return func(c *gin.Context) {
		requestId := uuid.New().String()
		c.Set(CosyRequestIDKey, requestId)
		c.Header("Request-ID", requestId)

		startTime := time.Now()
		ip := c.ClientIP()
		reqURL := c.Request.URL.String()
		reqMethod := c.Request.Method
		userAgent := c.Request.Header.Get("User-Agent")
		isWebSocket := isWebSocketUpgrade(c)

		// Avoid loading the entire body into memory: capture what the handler
		// reads, up to a limit.
		reqBodyBuf := newLimitedBuffer(maxAuditBodyBufferSize)
		if c.Request.Body != nil {
			c.Request.Body = newTeeReadCloser(c.Request.Body, reqBodyBuf)
		}

		writer := &responseWriter{
			body:           newLimitedBuffer(maxAuditBodyBufferSize),
			ResponseWriter: c.Writer,
		}
		c.Writer = writer

		logBuffer := NewLimitedLogBuffer(DefaultSessionLogBufferBytes)
		c.Set(CosyLogBufferKey, logBuffer)
		sessionLogger := newSessionLogger(requestId, requestId, logBuffer, GetLogger())
		c.Set(CosySessionLoggerKey, sessionLogger)

		// Deferred, so that a request whose handler panics is recorded too.
		panicked := true
		defer func() {
			if c.GetBool(CosySkipAuditKey) {
				return
			}

			// get the response meta
			status := c.Writer.Status()
			if panicked && !c.Writer.Written() {
				// The recovery middleware answers after this.
				status = http.StatusInternalServerError
			}
			// The goroutine outlives the request, and gin hands c to the next
			// request once this handler returns: everything it reads comes from
			// a copy taken now. Middleware around this one may still change the
			// headers.
			reqHeader := c.Request.Header.Clone()
			respHeader := c.Writer.Header().Clone()
			snapshot := c.Copy()
			snapshot.Request = c.Request.WithContext(c.Request.Context())
			snapshot.Request.Header = reqHeader

			reqBody := newAuditBody(reqBodyBuf, reqHeader)
			reqBody.size = max(reqBody.size, c.Request.ContentLength)
			respBody := newAuditBody(writer.body, respHeader)
			if writer.hijacked {
				respBody = auditBody{note: "[WebSocket Connection Established]"}
			}
			if c.GetBool(CosySkipAuditBodyKey) {
				reqBody = auditBody{note: "[body skipped: turned off for this route]"}
				respBody = reqBody
			}
			latency := time.Since(startTime).String()

			auditsInFlight.Add(1)
			go func() {
				defer auditsInFlight.Add(-1)
				defer func() {
					if r := recover(); r != nil {
						Error(r)
					}
				}()

				var sessionLogs []byte
				if logs, ok := snapshot.Get(CosyLogBufferKey); ok {
					sessionLogs, _ = json.Marshal(logs.(*LogBuffer).Snapshot())
				}
				mask := currentAuditMask.Load()
				respBodyRecord := respBody.record(mask)
				if panicked {
					respBodyRecord += " [handler panicked]"
				}
				sendAudit(snapshot, logMapHandler, map[string]string{
					FieldRequestID:     requestId,
					FieldCorrelationID: requestId,
					"ip":               ip,
					"req_url":          mask.url(reqURL),
					"req_method":       reqMethod,
					"req_header":       mask.header(reqHeader),
					"req_body":         reqBody.record(mask),
					"resp_header":      mask.header(respHeader),
					"resp_status_code": cast.ToString(status),
					"resp_body":        respBodyRecord,
					"latency":          latency,
					"session_logs":     string(sessionLogs),
					"is_websocket":     cast.ToString(isWebSocket),
					"user_agent":       userAgent,
					"call_stack":       string(debug.Stack()),
				})
			}()
		}()

		ctx := context.WithValue(c.Request.Context(), CosyLogBufferCtxKey, logBuffer)
		ctx = context.WithValue(ctx, CosySessionLoggerCtxKey, sessionLogger)
		// Profiles and stack traces show the labels: the route, not the URL,
		// whose query may carry a token.
		labels := pprof.Labels("request_id", requestId, "method", reqMethod, "path", c.FullPath())
		pprof.Do(ctx, labels, func(ctx context.Context) {
			c.Request = c.Request.WithContext(ctx)
			c.Set("pprofCtx", ctx)
			c.Next()
		})
		panicked = false
	}
}

// sendAudit hands one record to the log map handler and then to every
// consumer: either, both or neither of the audit destinations and SLS may be
// configured, and each gets the same logMap.
func sendAudit(c *gin.Context, logMapHandler func(*gin.Context, map[string]string), logMap map[string]string) {
	requestID := logMap[FieldRequestID]
	if logMapHandler != nil {
		if r := panicOf(func() { logMapHandler(c, logMap) }); r != nil {
			Errorf("audit log map handler panicked: %v", r)
			// It may have been about to hide something in these.
			for _, field := range []string{"req_body", "resp_body", "session_logs"} {
				logMap[field] = "[removed: the log map handler panicked]"
			}
		}
	}

	// Report to MonitorHub if available
	if monitorReporter := GetMonitorReporter(); monitorReporter != nil {
		if r := panicOf(func() { monitorReporter(requestID, logMap) }); r != nil {
			Errorf("monitor reporter panicked: %v", r)
		}
	}

	if hasAuditDestinations() {
		sendToDestinations(KindAudit, time.Now(), mapFields(logMap))
	}

	if settings.SLSSettings.Enable() {
		// Use audit producer for API audit logs
		producer := GetAuditProducer()
		if producer == nil {
			Warn("Audit SLS producer not initialized for API audit logging")
			return
		}
		err := slsSendLog(producer, settings.SLSSettings.ProjectName,
			settings.SLSSettings.APILogStoreName, Topic, settings.SLSSettings.GetSource(),
			sls.GenerateLog(uint32(time.Now().Unix()), logMap))
		// The producer counts and reports a full queue itself; a line per
		// record would only add to the load.
		if err != nil && !errors.Is(err, sls.ErrQueueFull) {
			Error(err)
		}
	}
}

func panicOf(f func()) (r any) {
	defer func() { r = recover() }()
	f()
	return nil
}
