package logger

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/uozi-tech/cosy/logintake"
	"github.com/uozi-tech/cosy/settings"
	"github.com/uozi-tech/cosy/sls"
)

type slsRecord struct {
	logstore, topic, source string
	fields                  map[string]string
}

type remoteCapture struct {
	mu      sync.Mutex
	sls     []slsRecord
	batches []logintake.Batch
	status  int
}

func (rc *remoteCapture) slsRecords() []slsRecord {
	rc.mu.Lock()
	defer rc.mu.Unlock()
	return append([]slsRecord(nil), rc.sls...)
}

func (rc *remoteCapture) intakeBatches() []logintake.Batch {
	rc.mu.Lock()
	defer rc.mu.Unlock()
	return append([]logintake.Batch(nil), rc.batches...)
}

// captureRemotes stands in for both remote paths: SLS producers are built
// unstarted and their records recorded at slsSendLog; the intake is an
// httptest server answering rc.status (200 when 0).
func captureRemotes(t *testing.T) (*remoteCapture, *httptest.Server) {
	t.Helper()
	rc := &remoteCapture{}

	prevFactory, prevSend := newSLSProducerFunc, slsSendLog
	newSLSProducerFunc = func(string) (*sls.Producer, error) {
		return sls.NewProducer(sls.ProducerConfig{Endpoint: "http://127.0.0.1:1"})
	}
	slsSendLog = func(_ *sls.Producer, _, logstore, topic, source string, l *sls.Log) error {
		fields := map[string]string{}
		for _, c := range l.Contents {
			fields[c.Key] = c.Value
		}
		rc.mu.Lock()
		rc.sls = append(rc.sls, slsRecord{logstore, topic, source, fields})
		rc.mu.Unlock()
		return nil
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != logintake.Path {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		zr, err := gzip.NewReader(r.Body)
		if err != nil {
			t.Errorf("intake body not gzip: %v", err)
			return
		}
		raw, _ := io.ReadAll(zr)
		var b logintake.Batch
		if err := json.Unmarshal(raw, &b); err != nil {
			t.Errorf("intake body: %v", err)
		}
		rc.mu.Lock()
		status := rc.status
		if status == 0 {
			rc.batches = append(rc.batches, b)
		}
		rc.mu.Unlock()
		if status != 0 {
			w.WriteHeader(status)
			return
		}
		_ = json.NewEncoder(w).Encode(logintake.Response{Inserted: len(b.Lines)})
	}))

	settleAudits(t)
	prevSLS, prevIntake := settings.SLSSettings, *settings.LogIntakeSettings
	prevAudit := auditProducer
	prevDiag := logIntakeDiagnostics
	t.Cleanup(func() {
		settleAudits(t)
		Sync()
		if auditProducer != nil && auditProducer != prevAudit {
			auditProducer.SafeClose()
		}
		auditProducer = prevAudit
		newSLSProducerFunc, slsSendLog = prevFactory, prevSend
		settings.SLSSettings = prevSLS
		*settings.LogIntakeSettings = prevIntake
		logIntakeDiagnostics = prevDiag
		srv.Close()
		Init(gin.DebugMode)
	})
	return rc, srv
}

func configureRemotes(t *testing.T, srv *httptest.Server, withSLS, withIntake bool) {
	t.Helper()
	settleAudits(t)
	settings.SLSSettings = &settings.SLS{}
	if withSLS {
		settings.SLSSettings = &settings.SLS{
			AccessKeyId: "id", AccessKeySecret: "secret", EndPoint: "127.0.0.1:1",
			ProjectName: "project", APILogStoreName: "sls-api", DefaultLogStoreName: "sls-default",
			Source: "test-host",
		}
	}
	*settings.LogIntakeSettings = settings.LogIntake{}
	if withIntake {
		*settings.LogIntakeSettings = settings.LogIntake{
			URL: srv.URL, Token: "tli1.test-token.sig", Service: "svc", Version: "9.9.9",
			Source: "test-host", APILogStoreID: "intake-api", DefaultLogStoreID: "intake-default",
			FlushTimeoutSeconds: 2,
		}
	}
	// What cosy.Boot does after logger.Init (InitAuditSLSProducer, without
	// its goroutine that would outlive the test).
	Init(gin.DebugMode)
	if withSLS {
		p, err := newSLSProducerFunc(Topic)
		if err != nil {
			t.Fatal(err)
		}
		auditProducer = p
	}
}

// emitProbes writes one run-log line and serves one audited request, and
// waits until the audit goroutine has passed both remote branches.
func emitProbes(t *testing.T) {
	t.Helper()
	GetLogger().Infow("runtime probe", "probe_key", "probe value", "n", 42)

	done := make(chan struct{})
	router := gin.New()
	router.Use(AuditMiddleware(func(*gin.Context, map[string]string) {}))
	router.GET("/probe", func(c *gin.Context) { c.String(http.StatusOK, "probe body") })
	settleAudits(t)
	prevReporter := GetMonitorReporter()
	SetMonitorReporter(func(string, map[string]string) { close(done) })
	t.Cleanup(func() { settleAudits(t); SetMonitorReporter(prevReporter) })
	router.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/probe?x=1", nil))
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("audit goroutine did not run")
	}
	settleAudits(t)
}

// settleAudits waits out audit goroutines, this test's or an earlier
// test's, before package globals they read are swapped.
func settleAudits(t *testing.T) {
	t.Helper()
	if !waitForAudits(5 * time.Second) {
		t.Fatal("audit goroutines still running")
	}
}

func slsByStore(recs []slsRecord, store string) []slsRecord {
	var out []slsRecord
	for _, r := range recs {
		if r.logstore == store {
			out = append(out, r)
		}
	}
	return out
}

func intakeLines(batches []logintake.Batch, store string) ([]logintake.Batch, []map[string]string) {
	var bs []logintake.Batch
	var lines []map[string]string
	for _, b := range batches {
		if b.LogStoreID != store {
			continue
		}
		bs = append(bs, b)
		for _, l := range b.Lines {
			m := map[string]string{}
			for _, f := range l.Fields {
				m[f[0]] = f[1]
			}
			lines = append(lines, m)
		}
	}
	return bs, lines
}

func findMsg(lines []map[string]string, msg string) map[string]string {
	for _, l := range lines {
		if l["msg"] == msg {
			return l
		}
	}
	return nil
}

func findSLSMsg(recs []slsRecord, msg string) map[string]string {
	for _, r := range recs {
		if r.fields["msg"] == msg {
			return r.fields
		}
	}
	return nil
}

func TestOnlySLSConfiguredSendsOnlyToSLS(t *testing.T) {
	rc, srv := captureRemotes(t)
	configureRemotes(t, srv, true, false)
	if !HasSLSSupport() || !HasRemoteRuntimeLogs() || !CanQueryCorrelationLogs() {
		t.Fatal("SLS support flags")
	}
	if len(LogIntakeStats()) != 0 {
		t.Fatal("direct streams started without [log_intake]")
	}
	emitProbes(t)
	Sync()

	recs := rc.slsRecords()
	if findSLSMsg(slsByStore(recs, "sls-default"), "runtime probe") == nil {
		t.Fatal("run log did not reach SLS")
	}
	audit := slsByStore(recs, "sls-api")
	if len(audit) != 1 || audit[0].topic != Topic || audit[0].source != "test-host" {
		t.Fatalf("SLS audit records: %+v", audit)
	}
	if len(rc.intakeBatches()) != 0 {
		t.Fatal("intake received batches without [log_intake]")
	}
}

func TestOnlyIntakeConfiguredSendsOnlyToIntake(t *testing.T) {
	rc, srv := captureRemotes(t)
	configureRemotes(t, srv, false, true)
	if HasSLSSupport() || !HasRemoteRuntimeLogs() || CanQueryCorrelationLogs() {
		t.Fatal("support flags with only the direct writer")
	}
	stats := LogIntakeStats()
	if len(stats) != 2 || stats["api"].Instance != stats["default"].Instance {
		t.Fatalf("streams: %+v", stats)
	}

	session := NewSessionLogger(context.Background())
	session.Info("session line")
	if n := len(session.Logs.Snapshot()); n != 0 {
		t.Fatalf("session logs buffered in memory with a remote run log: %d", n)
	}

	emitProbes(t)
	Sync()

	if len(rc.slsRecords()) != 0 {
		t.Fatal("SLS received records without [sls]")
	}
	batches := rc.intakeBatches()
	runtimeBatches, runtimeLines := intakeLines(batches, "intake-default")
	if findMsg(runtimeLines, "runtime probe") == nil || findMsg(runtimeLines, "session line") == nil {
		t.Fatalf("run log lines: %v", runtimeLines)
	}
	for _, b := range runtimeBatches {
		src := b.Source
		if src.Host != "test-host" || src.Service != "svc" || src.Version != "9.9.9" || src.Topic != "" ||
			len(src.Tags) != 1 || src.Tags[0] != [2]string{"type", "System"} {
			t.Fatalf("run log source: %+v", src)
		}
	}
	auditBatches, auditLines := intakeLines(batches, "intake-api")
	if len(auditLines) != 1 || auditLines[0]["req_url"] != "/probe?x=1" || auditLines[0]["resp_body"] != "probe body" {
		t.Fatalf("audit lines: %v", auditLines)
	}
	if src := auditBatches[0].Source; src.Topic != "audit" || len(src.Tags) != 1 || src.Tags[0] != [2]string{"type", "audit"} {
		t.Fatalf("audit source: %+v", src)
	}

	final := LogIntakeStats()
	if final["api"].SentLines != 1 || final["default"].SentLines == 0 || final["default"].Dropped() != 0 {
		t.Fatalf("final stats: %+v", final)
	}
}

func TestBothConfiguredSendTheSameFieldsBothWays(t *testing.T) {
	rc, srv := captureRemotes(t)
	configureRemotes(t, srv, true, true)
	emitProbes(t)
	Sync()

	recs := rc.slsRecords()
	batches := rc.intakeBatches()

	slsRuntime := findSLSMsg(slsByStore(recs, "sls-default"), "runtime probe")
	_, runtimeLines := intakeLines(batches, "intake-default")
	directRuntime := findMsg(runtimeLines, "runtime probe")
	if slsRuntime == nil || directRuntime == nil {
		t.Fatalf("run log missing: sls=%v direct=%v", slsRuntime, directRuntime)
	}
	if !maps.Equal(slsRuntime, directRuntime) {
		t.Fatalf("run log differs:\nsls    %v\ndirect %v", slsRuntime, directRuntime)
	}
	for _, k := range []string{"level", "time", "caller", "msg", "probe_key", "n"} {
		if _, ok := directRuntime[k]; !ok {
			t.Fatalf("run log lacks %q: %v", k, directRuntime)
		}
	}

	slsAudit := slsByStore(recs, "sls-api")
	_, auditLines := intakeLines(batches, "intake-api")
	if len(slsAudit) != 1 || len(auditLines) != 1 {
		t.Fatalf("audit: %d via SLS, %d direct", len(slsAudit), len(auditLines))
	}
	if !maps.Equal(slsAudit[0].fields, auditLines[0]) {
		t.Fatalf("audit differs:\nsls    %v\ndirect %v", slsAudit[0].fields, auditLines[0])
	}
}

func TestNeitherConfiguredSendsNothing(t *testing.T) {
	rc, srv := captureRemotes(t)
	configureRemotes(t, srv, false, false)
	if HasSLSSupport() || HasRemoteRuntimeLogs() || CanQueryCorrelationLogs() {
		t.Fatal("support flags with nothing configured")
	}
	session := NewSessionLogger(context.Background())
	session.Info("session line")
	if n := len(session.Logs.Snapshot()); n != 1 {
		t.Fatalf("session line not buffered without a remote run log: %d", n)
	}
	emitProbes(t)
	Sync()
	if len(rc.slsRecords()) != 0 || len(rc.intakeBatches()) != 0 {
		t.Fatal("records left the process with nothing configured")
	}
}

func TestPanicGoesToTheDirectRunLog(t *testing.T) {
	rc, srv := captureRemotes(t)
	configureRemotes(t, srv, false, true)
	LogPanicWithContext(context.Background(), "boom")
	Sync()
	_, lines := intakeLines(rc.intakeBatches(), "intake-default")
	for _, l := range lines {
		if l["type"] == "Panic" && l["level"] == "critical" && strings.Contains(l["msg"], "boom") {
			return
		}
	}
	t.Fatalf("panic line missing: %v", lines)
}

type recordingDestination struct {
	mu     sync.Mutex
	lines  [][][2]string
	closed bool
}

func (d *recordingDestination) Send(_ time.Time, fields [][2]string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.lines = append(d.lines, fields)
}

func (d *recordingDestination) Close(context.Context) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.closed = true
	return nil
}

func (d *recordingDestination) msgs() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	var out []string
	for _, l := range d.lines {
		for _, f := range l {
			if f[0] == "msg" {
				out = append(out, f[1])
			}
		}
	}
	return out
}

type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func TestSenderErrorsDoNotRecurseIntoTheLog(t *testing.T) {
	rc, srv := captureRemotes(t)
	rc.status = http.StatusInternalServerError
	diag := &lockedBuffer{}
	logIntakeDiagnostics = diag
	configureRemotes(t, srv, false, true)
	settings.LogIntakeSettings.FlushTimeoutSeconds = 1

	watch := &recordingDestination{}
	RegisterDestination(KindRuntime, watch)

	Info("the only application line")
	deadline := time.Now().Add(10 * time.Second)
	for LogIntakeStats()["default"].Retries < 3 {
		if time.Now().After(deadline) {
			t.Fatal("sender did not retry")
		}
		time.Sleep(10 * time.Millisecond)
	}
	Sync()

	if msgs := watch.msgs(); len(msgs) != 1 || msgs[0] != "the only application line" {
		t.Fatalf("run log received %v: the sender logged into the log it feeds", msgs)
	}
	if !watch.closed {
		t.Fatal("Sync did not close the registered destination")
	}
	out := diag.String()
	if !strings.Contains(out, "intake unavailable") || !strings.Contains(out, "dropped") {
		t.Fatalf("sender diagnostics: %q", out)
	}
	if strings.Contains(out, "test-token") {
		t.Fatal("token in diagnostics")
	}
}

func TestRepeatedInitClosesTheOldStreams(t *testing.T) {
	rc, srv := captureRemotes(t)
	configureRemotes(t, srv, false, true)
	first := LogIntakeStats()["default"].Instance
	Info("before re-init")
	Init(gin.DebugMode)
	second := LogIntakeStats()["default"].Instance
	if first == second || second == "" {
		t.Fatalf("instances %q then %q", first, second)
	}
	// The old stream flushed on close, without waiting for Sync.
	var oldLines int
	for _, b := range rc.intakeBatches() {
		if b.Source.Instance == first {
			oldLines += len(b.Lines)
		}
	}
	if oldLines == 0 {
		t.Fatal("old stream was not flushed when Init replaced it")
	}
}

func TestRegisteredDestinationsAndCorrelationQuery(t *testing.T) {
	_, srv := captureRemotes(t)
	configureRemotes(t, srv, false, false)

	runtime, audit := &recordingDestination{}, &recordingDestination{}
	unregister := RegisterDestination(KindRuntime, runtime)
	RegisterDestination(KindAudit, audit)
	if !HasRemoteRuntimeLogs() {
		t.Fatal("a registered runtime destination is a remote run log")
	}
	Info("to the registered destination")
	emitProbes(t)
	if msgs := runtime.msgs(); len(msgs) < 2 || msgs[0] != "to the registered destination" {
		t.Fatalf("runtime destination got %v", msgs)
	}
	audit.mu.Lock()
	n := len(audit.lines)
	audit.mu.Unlock()
	if n != 1 {
		t.Fatalf("audit destination got %d records", n)
	}
	unregister()
	Info("after unregister")
	for _, m := range runtime.msgs() {
		if m == "after unregister" {
			t.Fatal("unregistered destination still receives")
		}
	}

	if CanQueryCorrelationLogs() {
		t.Fatal("no SLS and no query set")
	}
	SetCorrelationLogQuery(func(_ context.Context, id string, _, _ int64) ([]LogItem, error) {
		return []LogItem{{Message: "from " + id}}, nil
	})
	t.Cleanup(func() { SetCorrelationLogQuery(nil) })
	items, err := QueryCorrelationLogs(context.Background(), "abc", 0, 1)
	if !CanQueryCorrelationLogs() || err != nil || len(items) != 1 || items[0].Message != "from abc" {
		t.Fatalf("custom query: %v %v", items, err)
	}
	SetCorrelationLogQuery(nil)
	if items, err := QueryCorrelationLogs(context.Background(), "abc", 0, 1); err != nil || items != nil {
		t.Fatal("nil should restore the SLS query, which answers nothing without SLS")
	}
}

func TestJSONLineFieldsSortsAndFormatsLikeSLS(t *testing.T) {
	fields, err := jsonLineFields([]byte(`{"msg":"m","time":1733400000.5,"n":3,"ok":true,"nested":{"a":1}}`))
	if err != nil {
		t.Fatal(err)
	}
	want := [][2]string{{"msg", "m"}, {"n", "3"}, {"nested", "map[a:1]"}, {"ok", "true"}, {"time", "1.7334000005e+09"}}
	if len(fields) != len(want) {
		t.Fatalf("%v", fields)
	}
	for i := range want {
		if fields[i] != want[i] {
			t.Fatalf("field %d = %v, want %v", i, fields[i], want[i])
		}
	}
}

func TestSyncWaitsForAuditsInFlight(t *testing.T) {
	rc, srv := captureRemotes(t)
	configureRemotes(t, srv, false, true)
	router := gin.New()
	router.Use(AuditMiddleware(func(*gin.Context, map[string]string) { time.Sleep(200 * time.Millisecond) }))
	router.GET("/slow-audit", func(c *gin.Context) { c.Status(http.StatusNoContent) })
	router.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/slow-audit", nil))
	Sync()
	_, lines := intakeLines(rc.intakeBatches(), "intake-api")
	if len(lines) != 1 || lines[0]["req_url"] != "/slow-audit" {
		t.Fatalf("audit of the last request lost at Sync: %v", lines)
	}
}
