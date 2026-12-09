package logger

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime"
	"runtime/debug"
	"runtime/pprof"
	"strings"
	"sync/atomic"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/spf13/cast"
	"github.com/uozi-tech/cosy/settings"
	"github.com/uozi-tech/cosy/sls"
)

const (
	CosyLogBufferKey       = "cosy_log_buffer"
	CosyRequestIDKey       = "cosy_request_id"
	CosySkipAuditKey       = "cosy_skip_audit"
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
	body *limitedBuffer
}

func (w responseWriter) Write(b []byte) (int, error) {
	w.body.Write(b)
	return w.ResponseWriter.Write(b)
}

// isWebSocketUpgrade checks if the request is a WebSocket upgrade request
func isWebSocketUpgrade(c *gin.Context) bool {
	return strings.ToLower(c.GetHeader("Connection")) == "upgrade" &&
		strings.ToLower(c.GetHeader("Upgrade")) == "websocket"
}

// limitedBuffer is an io.Writer that stores up to max bytes in memory.
// It records whether the content was truncated due to reaching the limit.
type limitedBuffer struct {
	buf       bytes.Buffer
	max       int
	truncated bool
}

func newLimitedBuffer(max int) *limitedBuffer {
	lb := &limitedBuffer{max: max}
	return lb
}

func (l *limitedBuffer) Write(p []byte) (int, error) {
	remaining := l.max - l.buf.Len()
	if remaining <= 0 {
		l.truncated = true
		return len(p), nil
	}
	if len(p) > remaining {
		l.truncated = true
		_, _ = l.buf.Write(p[:remaining])
		return len(p), nil
	}
	return l.buf.Write(p)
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

// shouldCaptureRequestBody decides whether to capture request body content using an allowlist.
// Only textual media types are captured; all other types are skipped by default.
func shouldCaptureRequestBody(contentType string) bool {
	if contentType == "" {
		return true
	}
	mediaType, _, err := mime.ParseMediaType(contentType)
	if err != nil || mediaType == "" {
		mediaType = strings.ToLower(strings.TrimSpace(contentType))
	} else {
		mediaType = strings.ToLower(mediaType)
	}
	if strings.HasPrefix(mediaType, "text/") {
		return true
	}
	switch mediaType {
	case "application/json",
		"application/xml",
		"application/x-www-form-urlencoded",
		"application/graphql",
		"application/problem+json":
		return true
	default:
		return false
	}
}

// SkipAuditMiddleware marks the request to skip audit logging
func SkipAuditMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Set(CosySkipAuditKey, true)
		c.Next()
	}
}

func AuditMiddleware(logMapHandler func(*gin.Context, map[string]string)) gin.HandlerFunc {
	return func(c *gin.Context) {
		requestId := uuid.New().String()
		c.Set(CosyRequestIDKey, requestId)
		c.Header("Request-ID", requestId)

		startTime := time.Now()
		ip := c.ClientIP()
		reqURL := c.Request.URL.String()
		reqHeader := c.Request.Header
		reqMethod := c.Request.Method
		userAgent := c.Request.Header.Get("User-Agent")
		isWebSocket := isWebSocketUpgrade(c)

		var reqBody string
		var bodyBuf *limitedBuffer
		var captureBody bool
		var skipBodyReason string

		// For WebSocket upgrade requests, don't read the body as it's typically empty
		// and we don't want to interfere with the upgrade process. For normal requests,
		// avoid loading entire body into memory; use TeeReader to capture up to a limit.
		if !isWebSocket && c.Request.Body != nil {
			contentType := c.GetHeader("Content-Type")
			if shouldCaptureRequestBody(contentType) {
				bodyBuf = newLimitedBuffer(maxAuditBodyBufferSize)
				c.Request.Body = newTeeReadCloser(c.Request.Body, bodyBuf)
				captureBody = true
			} else {
				skipBodyReason = contentType
			}
		}

		var responseBodyWriter *responseWriter

		// For WebSocket upgrades, don't wrap the response writer as it will interfere
		// with the WebSocket handshake
		if !isWebSocket {
			responseBodyWriter = &responseWriter{
				body:           newLimitedBuffer(maxAuditBodyBufferSize),
				ResponseWriter: c.Writer,
			}
			c.Writer = responseBodyWriter
		}

		logBuffer := NewLimitedLogBuffer(DefaultSessionLogBufferBytes)
		c.Set(CosyLogBufferKey, logBuffer)
		sessionLogger := newSessionLogger(requestId, requestId, logBuffer, GetLogger())
		c.Set(CosySessionLoggerKey, sessionLogger)

		pprofLabels := pprof.Labels("request_id", requestId, "method", reqMethod, "path", reqURL)
		ctx := context.WithValue(c.Request.Context(), CosyLogBufferCtxKey, logBuffer)
		ctx = context.WithValue(ctx, CosySessionLoggerCtxKey, sessionLogger)
		ctx = pprof.WithLabels(ctx, pprofLabels)
		c.Request = c.Request.WithContext(ctx)

		pprof.Do(ctx, pprofLabels, func(ctx context.Context) {
			c.Set("pprofCtx", ctx)
			c.Next()
		})

		// Prepare request body preview after handler consumed the body
		if captureBody && bodyBuf != nil {
			reqBody = bodyBuf.String()
			if bodyBuf.truncated {
				reqBody += " [truncated]"
			}
		} else if skipBodyReason != "" {
			reqBody = "[body skipped: " + skipBodyReason + "]"
		}

		// get the response meta
		respStatusCode := cast.ToString(c.Writer.Status())
		respHeader := c.Writer.Header()
		var respBody string
		if !isWebSocket && responseBodyWriter != nil {
			respBody = responseBodyWriter.body.String()
			if responseBodyWriter.body.truncated {
				respBody += " [truncated]"
			}
		} else if isWebSocket {
			// For WebSocket upgrades, just note that it's a WebSocket connection
			respBody = "[WebSocket Connection Established]"
		}
		latency := time.Since(startTime).String()

		// The goroutine outlives the request, and gin hands c to the next
		// request once this handler returns: everything it reads comes from
		// a copy taken now.
		snapshot := c.Copy()
		auditsInFlight.Add(1)
		go func() {
			defer auditsInFlight.Add(-1)
			defer func() {
				if r := recover(); r != nil {
					Error(r)
				}
			}()

			// Skip audit logging if marked by SkipAuditMiddleware
			if skipAudit, exists := snapshot.Get(CosySkipAuditKey); exists && skipAudit.(bool) {
				return
			}

			ctxLogs, ok := snapshot.Get(CosyLogBufferKey)
			var sqlLogsBytes []byte
			if ok {
				logs := ctxLogs.(*LogBuffer)
				sqlLogsBytes, _ = json.Marshal(logs.Snapshot())
			}
			reqHeaderBytes, _ := json.Marshal(reqHeader)
			respHeaderBytes, _ := json.Marshal(respHeader)

			logMap := map[string]string{
				FieldRequestID:     requestId,
				FieldCorrelationID: requestId,
				"ip":               ip,
				"req_url":          reqURL,
				"req_method":       reqMethod,
				"req_header":       string(reqHeaderBytes),
				"req_body":         reqBody,
				"resp_header":      string(respHeaderBytes),
				"resp_status_code": respStatusCode,
				"resp_body":        respBody,
				"latency":          latency,
				"session_logs":     string(sqlLogsBytes),
				"is_websocket":     cast.ToString(isWebSocket),
				"user_agent":       userAgent,
				"call_stack":       string(debug.Stack()),
			}

			logMapHandler(snapshot, logMap)

			// Report to MonitorHub if available
			if monitorReporter := GetMonitorReporter(); monitorReporter != nil {
				monitorReporter(requestId, logMap)
			}

			// The audit destinations and SLS are independent: either, both
			// or neither may be configured, and each gets the same logMap.
			if hasAuditDestinations() {
				sendToDestinations(KindAudit, time.Now(), mapFields(logMap))
			}

			if settings.SLSSettings.Enable() {
				slsLog := sls.GenerateLog(uint32(time.Now().Unix()), logMap)

				// Use audit producer for API audit logs
				auditProducer := GetAuditProducer()
				if auditProducer != nil {
					err := slsSendLog(auditProducer, settings.SLSSettings.ProjectName,
						settings.SLSSettings.APILogStoreName, Topic, settings.SLSSettings.GetSource(), slsLog)
					if err != nil {
						Error(err)
					}
				} else {
					Warn("Audit SLS producer not initialized for API audit logging")
				}
			}
		}()
	}
}
