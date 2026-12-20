package logger

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/uozi-tech/cosy/settings"
	"github.com/uozi-tech/cosy/sls"
)

// captureConsole redirects the console of the loggers built after it. Call it
// after captureRemotes, whose cleanup builds a logger on the real console.
func captureConsole(t *testing.T) func() string {
	t.Helper()
	f, err := os.Create(filepath.Join(t.TempDir(), "console"))
	if err != nil {
		t.Fatal(err)
	}
	stdout, stderr := os.Stdout, os.Stderr
	os.Stdout, os.Stderr = f, f
	t.Cleanup(func() {
		settleAudits(t)
		os.Stdout, os.Stderr = stdout, stderr
		Init(gin.DebugMode)
		_ = f.Close()
	})
	return func() string {
		out, err := os.ReadFile(f.Name())
		if err != nil {
			t.Fatal(err)
		}
		return string(out)
	}
}

// realProducers lets the logger send through started producers to srv, which
// stands in for SLS, and still records what it sends.
func realProducers(t *testing.T, srv *httptest.Server) {
	t.Helper()
	newSLSProducerFunc = func(tag string) (*sls.Producer, error) {
		p, err := sls.NewProducer(sls.ProducerConfig{Endpoint: srv.URL, MaxBatchDelay: 5 * time.Millisecond, LogFunc: slsLogFunc()})
		if err == nil {
			p.Start()
		}
		return p, err
	}
	record := slsSendLog
	slsSendLog = func(p *sls.Producer, project, logstore, topic, source string, l *sls.Log) error {
		_ = record(p, project, logstore, topic, source, l)
		return p.SendLog("", logstore, topic, source, l)
	}
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); !ok(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("no %s", what)
		}
	}
}

func TestSLSFailuresStayOutOfSLS(t *testing.T) {
	rc, srv := captureRemotes(t)
	console := captureConsole(t)
	refusing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	}))
	defer refusing.Close()
	realProducers(t, refusing)
	configureRemotes(t, srv, true, false)

	Info("the only application line")
	waitFor(t, "report on the console", func() bool { return strings.Contains(console(), "403") })
	time.Sleep(50 * time.Millisecond)
	Sync()
	if recs := slsByStore(rc.slsRecords(), "sls-default"); len(recs) != 1 || recs[0].fields["msg"] != "the only application line" {
		t.Errorf("SLS was sent %v", recs)
	}
}

func TestPanicsShareTheProducerOfTheLogger(t *testing.T) {
	rc, srv := captureRemotes(t)
	var producers atomic.Int32
	build := newSLSProducerFunc
	newSLSProducerFunc = func(tag string) (*sls.Producer, error) {
		producers.Add(1)
		return build(tag)
	}
	configureRemotes(t, srv, true, false)
	before := producers.Load()
	for range 10 {
		LogPanicWithContext(context.Background(), "boom")
	}
	if n := producers.Load() - before; n != 0 {
		t.Errorf("10 panics created %d producers", n)
	}
	if n := len(slsByStore(rc.slsRecords(), "sls-default")); n != 10 {
		t.Errorf("SLS received %d of 10 panics", n)
	}
}

// The signal cancels the context, the server then drains for seconds.
func TestAuditProducerWorksUntilSync(t *testing.T) {
	_, srv := captureRemotes(t)
	var received atomic.Int32
	store := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { received.Add(1) }))
	defer store.Close()
	realProducers(t, store)
	configureRemotes(t, srv, true, false)

	ctx, cancel := context.WithCancel(context.Background())
	if err := InitAuditSLSProducer(ctx); err != nil {
		t.Fatal(err)
	}
	producer := GetAuditProducer()
	cancel()
	time.Sleep(50 * time.Millisecond)

	router := gin.New()
	router.Use(AuditMiddleware(func(*gin.Context, map[string]string) { time.Sleep(100 * time.Millisecond) }))
	router.GET("/", func(c *gin.Context) { c.Status(http.StatusNoContent) })
	router.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil))
	Sync()
	if received.Load() != 1 {
		t.Error("the audit of a request served while draining is lost")
	}
	if err := producer.SendLog("", "store", "", "", &sls.Log{}); err == nil {
		t.Error("Sync left the audit producer open")
	}
}

func TestSyncDoesNotWaitForAnSLSThatDoesNotAnswer(t *testing.T) {
	_, srv := captureRemotes(t)
	console := captureConsole(t)
	release := make(chan struct{})
	stuck := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-release }))
	defer stuck.Close()
	defer close(release)
	realProducers(t, stuck)
	configureRemotes(t, srv, true, false)
	settings.SLSSettings.FlushTimeoutSeconds = 1

	Info("never delivered")
	start := time.Now()
	Sync()
	if d := time.Since(start); d > 4*time.Second {
		t.Errorf("Sync took %s", d)
	}
	if !strings.Contains(console(), "dropped logs") {
		t.Errorf("the loss is not on the console: %s", console())
	}
}

// The producer reports a full queue every few seconds; a line for each log
// would be one more burden in the moment there are too many already.
func TestAFullQueueIsNotReportedPerLog(t *testing.T) {
	_, srv := captureRemotes(t)
	console := captureConsole(t)
	configureRemotes(t, srv, true, false)
	settleAudits(t)
	slsSendLog = func(*sls.Producer, string, string, string, string, *sls.Log) error { return sls.ErrQueueFull }

	Info("application line")
	router := gin.New()
	router.Use(AuditMiddleware(nil))
	router.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil))
	settleAudits(t)
	if out := console(); strings.Count(out, "\n") != 1 || !strings.Contains(out, "application line") {
		t.Errorf("console: %s", out)
	}
}

func TestLinesAfterSyncAreQuiet(t *testing.T) {
	_, srv := captureRemotes(t)
	console := captureConsole(t)
	realProducers(t, srv)
	configureRemotes(t, srv, true, false)
	session := NewSessionLogger(context.Background())
	Sync()

	Info("after sync")
	session.Info("session after sync")
	LogPanicWithContext(context.Background(), "boom")
	if out := console(); strings.Count(out, "\n") != 2 || strings.Contains(out, "write error") {
		t.Errorf("console: %s", out)
	}
}
