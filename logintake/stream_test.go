package logintake

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

const testToken = "tli1.secret-token-value.sig"

type received struct {
	header http.Header
	body   []byte
	batch  Batch
}

type intakeServer struct {
	t   *testing.T
	srv *httptest.Server

	mu      sync.Mutex
	got     []received
	reply   func(n int, b Batch, w http.ResponseWriter) bool
	calls   int
	release chan struct{}
}

// newIntakeServer answers 200 unless reply handles the request (returns
// true). Accepted batches are recorded.
func newIntakeServer(t *testing.T, reply func(n int, b Batch, w http.ResponseWriter) bool) *intakeServer {
	is := &intakeServer{t: t, reply: reply}
	is.srv = httptest.NewServer(http.HandlerFunc(is.handle))
	t.Cleanup(is.srv.Close)
	return is
}

func (is *intakeServer) handle(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != Path || r.Method != http.MethodPost {
		http.Error(w, "wrong endpoint", http.StatusNotFound)
		return
	}
	raw, _ := io.ReadAll(r.Body)
	zr, err := gzip.NewReader(bytes.NewReader(raw))
	if err != nil {
		is.t.Errorf("body is not gzip: %v", err)
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	plain, err := io.ReadAll(zr)
	if err != nil {
		is.t.Errorf("gzip body unreadable: %v", err)
	}
	var b Batch
	if err := json.Unmarshal(plain, &b); err != nil {
		is.t.Errorf("body is not a batch: %v", err)
	}
	is.mu.Lock()
	n := is.calls
	is.calls++
	reply := is.reply
	is.mu.Unlock()
	if reply != nil && reply(n, b, w) {
		return
	}
	is.mu.Lock()
	is.got = append(is.got, received{header: r.Header.Clone(), body: raw, batch: b})
	is.mu.Unlock()
	_ = json.NewEncoder(w).Encode(Response{Inserted: len(b.Lines)})
}

func (is *intakeServer) batches() []received {
	is.mu.Lock()
	defer is.mu.Unlock()
	return append([]received(nil), is.got...)
}

func (is *intakeServer) lines() []Line {
	var out []Line
	for _, r := range is.batches() {
		out = append(out, r.batch.Lines...)
	}
	return out
}

func (is *intakeServer) callCount() int {
	is.mu.Lock()
	defer is.mu.Unlock()
	return is.calls
}

func refuse(w http.ResponseWriter, status int, code string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(ErrorBody{Code: code, Message: "refused for the test"})
}

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func testConfig(url string, diag io.Writer) Config {
	return Config{
		URL:                 url,
		Token:               testToken,
		LogStoreID:          "store-a",
		Host:                "host-1",
		Service:             "svc",
		Version:             "1.0.0",
		Topic:               "audit",
		Tags:                [][2]string{{"type", "audit"}},
		MaxBatchLines:       1000,
		MaxBatchDelay:       20 * time.Millisecond,
		RetryBase:           5 * time.Millisecond,
		RetryMax:            20 * time.Millisecond,
		AuthRetry:           40 * time.Millisecond,
		RequestTimeout:      2 * time.Second,
		Diagnostics:         diag,
		DiagnosticsInterval: time.Hour,
	}
}

func mustNew(t *testing.T, cfg Config) *Stream {
	t.Helper()
	s, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = s.Close(ctx)
	})
	return s
}

func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func sendN(s *Stream, from, n int) {
	for i := from; i < from+n; i++ {
		s.Send(time.Unix(1700000000, int64(i)), [][2]string{{"msg", "line " + strconv.Itoa(i)}, {"level", "info"}})
	}
}

func closeWithin(t *testing.T, s *Stream, d time.Duration) error {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), d)
	defer cancel()
	return s.Close(ctx)
}

func TestBatchByLineCountAndDelay(t *testing.T) {
	is := newIntakeServer(t, nil)
	cfg := testConfig(is.srv.URL, &syncBuffer{})
	cfg.MaxBatchLines = 3
	cfg.MaxBatchDelay = 200 * time.Millisecond
	s := mustNew(t, cfg)

	sendN(s, 0, 7)
	eventually(t, "two full batches", func() bool { return len(is.batches()) >= 2 })
	got := is.batches()
	if len(got[0].batch.Lines) != 3 || len(got[1].batch.Lines) != 3 {
		t.Fatalf("full batches: %d and %d lines", len(got[0].batch.Lines), len(got[1].batch.Lines))
	}
	if len(got) != 2 {
		t.Fatalf("the seventh line went out before the delay: %d batches", len(got))
	}
	start := time.Now()
	eventually(t, "the partial batch", func() bool { return len(is.batches()) == 3 })
	if len(is.batches()[2].batch.Lines) != 1 {
		t.Fatal("partial batch should hold the seventh line")
	}
	if time.Since(start) > 2*time.Second {
		t.Fatal("partial batch waited far past the delay")
	}
}

func TestBatchByBytes(t *testing.T) {
	is := newIntakeServer(t, nil)
	cfg := testConfig(is.srv.URL, &syncBuffer{})
	cfg.MaxBatchBytes = 4 << 10
	cfg.MaxBatchDelay = time.Hour
	s := mustNew(t, cfg)

	big := strings.Repeat("x", 1500)
	for i := 0; i < 3; i++ {
		s.Send(time.Now(), [][2]string{{"msg", big}})
	}
	eventually(t, "a batch sealed by size", func() bool { return len(is.batches()) == 1 })
	if n := len(is.batches()[0].batch.Lines); n != 3 {
		t.Fatalf("size-sealed batch has %d lines, want 3", n)
	}
}

func TestRequestShapeAndContiguousSeq(t *testing.T) {
	is := newIntakeServer(t, nil)
	cfg := testConfig(is.srv.URL+"/", &syncBuffer{})
	cfg.MaxBatchLines = 4
	s := mustNew(t, cfg)

	sendN(s, 0, 10)
	eventually(t, "ten lines", func() bool { return len(is.lines()) == 10 })

	r := is.batches()[0]
	if got := r.header.Get("Authorization"); got != "Bearer "+testToken {
		t.Fatalf("Authorization = %q", got)
	}
	if r.header.Get("Content-Encoding") != "gzip" || r.header.Get("Content-Type") != "application/json" {
		t.Fatalf("headers: %v", r.header)
	}
	b := r.batch
	if b.LogStoreID != "store-a" || b.Source.Host != "host-1" || b.Source.Service != "svc" ||
		b.Source.Version != "1.0.0" || b.Source.Topic != "audit" || b.Source.Instance != s.Instance() {
		t.Fatalf("source: %+v", b)
	}
	if len(b.Source.Tags) != 1 || b.Source.Tags[0] != [2]string{"type", "audit"} {
		t.Fatalf("tags: %v", b.Source.Tags)
	}
	for i, l := range is.lines() {
		if l.Seq != int64(i) {
			t.Fatalf("line %d has seq %d", i, l.Seq)
		}
		if l.TimeUnixNano != time.Unix(1700000000, int64(i)).UnixNano() {
			t.Fatalf("line %d time %d", i, l.TimeUnixNano)
		}
		if l.Fields[0] != [2]string{"msg", "line " + strconv.Itoa(i)} {
			t.Fatalf("line %d fields %v", i, l.Fields)
		}
	}
}

func TestRetryResendsTheSameBytes(t *testing.T) {
	var mu sync.Mutex
	var bodies [][]byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		mu.Lock()
		bodies = append(bodies, raw)
		n := len(bodies)
		mu.Unlock()
		if n <= 2 {
			refuse(w, http.StatusServiceUnavailable, CodeUnavailable)
			return
		}
		_ = json.NewEncoder(w).Encode(Response{Inserted: 3})
	}))
	defer srv.Close()
	s := mustNew(t, testConfig(srv.URL, &syncBuffer{}))
	sendN(s, 0, 3)
	eventually(t, "the third attempt", func() bool { mu.Lock(); defer mu.Unlock(); return len(bodies) == 3 })
	mu.Lock()
	defer mu.Unlock()
	if !bytes.Equal(bodies[0], bodies[1]) || !bytes.Equal(bodies[1], bodies[2]) {
		t.Fatal("a retried batch changed")
	}
	eventually(t, "stats", func() bool { return s.Stats().SentLines == 3 })
	if st := s.Stats(); st.Retries != 2 || st.SentBatches != 1 {
		t.Fatalf("stats: %+v", st)
	}
}

func TestInvalidBatchIsDropped(t *testing.T) {
	diag := &syncBuffer{}
	is := newIntakeServer(t, func(_ int, b Batch, w http.ResponseWriter) bool {
		if b.Lines[0].Seq < 2 {
			refuse(w, http.StatusBadRequest, CodeInvalidBatch)
			return true
		}
		return false
	})
	s := mustNew(t, testConfig(is.srv.URL, diag))
	sendN(s, 0, 2)
	eventually(t, "the drop", func() bool { return s.Stats().DroppedInvalid == 2 })
	sendN(s, 2, 1)
	eventually(t, "the next batch and the notice", func() bool { return len(is.lines()) == 2 })
	lines := is.lines()
	if lines[0].Seq != 2 {
		t.Fatalf("next batch starts at seq %d", lines[0].Seq)
	}
	if !hasField(lines[1], "logintake_dropped", "2") {
		t.Fatalf("no in-band notice of the drop: %v", lines[1].Fields)
	}
	if !strings.Contains(diag.String(), "invalid_batch") {
		t.Fatalf("diagnostics: %q", diag.String())
	}
}

func hasField(l Line, k, v string) bool {
	for _, f := range l.Fields {
		if f[0] == k && f[1] == v {
			return true
		}
	}
	return false
}

func TestTooLargeIsSplitThenSingleLineDropped(t *testing.T) {
	is := newIntakeServer(t, func(_ int, b Batch, w http.ResponseWriter) bool {
		for _, l := range b.Lines {
			if l.Seq == 5 || len(b.Lines) > 2 {
				refuse(w, http.StatusRequestEntityTooLarge, CodeTooLarge)
				return true
			}
		}
		return false
	})
	cfg := testConfig(is.srv.URL, &syncBuffer{})
	cfg.MaxBatchDelay = time.Hour
	s := mustNew(t, cfg)
	sendN(s, 0, 8)
	if err := closeWithin(t, s, 5*time.Second); err != nil {
		t.Fatal(err)
	}
	var seqs []int64
	for _, l := range is.lines() {
		seqs = append(seqs, l.Seq)
	}
	if fmt.Sprint(seqs) != "[0 1 2 3 4 6 7]" {
		t.Fatalf("delivered seqs %v", seqs)
	}
	for _, r := range is.batches() {
		if len(r.batch.Lines) > 2 {
			t.Fatal("a refused size went through")
		}
	}
	if st := s.Stats(); st.DroppedTooLarge != 1 || st.SentLines != 7 {
		t.Fatalf("stats: %+v", st)
	}
}

func TestOversizedBatchIsSplitBeforeSending(t *testing.T) {
	is := newIntakeServer(t, nil)
	cfg := testConfig(is.srv.URL, &syncBuffer{})
	cfg.MaxBatchBytes = 64 << 20
	cfg.MaxBatchDelay = time.Hour
	s := mustNew(t, cfg)
	noise := func(n int) string {
		b := make([]byte, n)
		_, _ = rand.Read(b)
		return base64.StdEncoding.EncodeToString(b)
	}
	// Base64 of random bytes keeps about 3/4 of its size under gzip, so two
	// 6 MiB lines cannot share one body under the wire limit, and one of
	// 10 MiB cannot be sent at all.
	s.Send(time.Now(), [][2]string{{"msg", noise(4500 << 10)}})
	s.Send(time.Now(), [][2]string{{"msg", noise(4500 << 10)}})
	s.Send(time.Now(), [][2]string{{"msg", noise(7500 << 10)}})
	if err := closeWithin(t, s, 20*time.Second); err != nil {
		t.Fatal(err)
	}
	got := is.batches()
	if len(got) != 2 {
		t.Fatalf("%d requests, want the two lines sent apart", len(got))
	}
	for _, r := range got {
		if len(r.body) > MaxWireBytes-1<<20 {
			t.Fatalf("a body of %d bytes went out", len(r.body))
		}
	}
	if st := s.Stats(); st.DroppedTooLarge != 1 || st.SentLines != 2 {
		t.Fatalf("stats: %+v", st)
	}
}

func TestAuthFailureKeepsBatchAndRetriesSlowly(t *testing.T) {
	diag := &syncBuffer{}
	is := newIntakeServer(t, func(n int, _ Batch, w http.ResponseWriter) bool {
		switch n {
		case 0:
			refuse(w, http.StatusUnauthorized, CodeTokenInvalid)
			return true
		case 1:
			refuse(w, http.StatusForbidden, CodeStoreNotGranted)
			return true
		}
		return false
	})
	cfg := testConfig(is.srv.URL, diag)
	cfg.AuthRetry = 150 * time.Millisecond
	cfg.DiagnosticsInterval = time.Hour
	s := mustNew(t, cfg)
	start := time.Now()
	sendN(s, 0, 2)
	eventually(t, "delivery after the token is accepted", func() bool { return len(is.lines()) == 2 })
	if elapsed := time.Since(start); elapsed < 150*time.Millisecond {
		t.Fatalf("two auth retries took only %s", elapsed)
	}
	st := s.Stats()
	if st.Dropped() != 0 || st.Retries != 2 {
		t.Fatalf("stats: %+v", st)
	}
	out := diag.String()
	if strings.Count(out, "\n") != 1 || !strings.Contains(out, "token_invalid") {
		t.Fatalf("auth complaint not limited to one line: %q", out)
	}
	if strings.Contains(out, testToken) || strings.Contains(out, "secret-token") {
		t.Fatal("token in diagnostics")
	}
}

func TestRetryAfterIsHonored(t *testing.T) {
	is := newIntakeServer(t, func(n int, _ Batch, w http.ResponseWriter) bool {
		if n == 0 {
			w.Header().Set("Retry-After", "1")
			refuse(w, http.StatusServiceUnavailable, CodeUnavailable)
			return true
		}
		return false
	})
	s := mustNew(t, testConfig(is.srv.URL, &syncBuffer{}))
	start := time.Now()
	sendN(s, 0, 1)
	eventually(t, "delivery", func() bool { return len(is.lines()) == 1 })
	if elapsed := time.Since(start); elapsed < 900*time.Millisecond {
		t.Fatalf("retried after %s despite Retry-After: 1", elapsed)
	}
}

type flakyTransport struct {
	mu    sync.Mutex
	fails int
	next  http.RoundTripper
	tries int
}

func (f *flakyTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	f.mu.Lock()
	f.tries++
	fail := f.tries <= f.fails
	f.mu.Unlock()
	if fail {
		return nil, errors.New("connection refused")
	}
	return f.next.RoundTrip(r)
}

func TestNetworkErrorIsRetried(t *testing.T) {
	is := newIntakeServer(t, nil)
	cfg := testConfig(is.srv.URL, &syncBuffer{})
	cfg.HTTPClient = &http.Client{Transport: &flakyTransport{fails: 3, next: http.DefaultTransport}}
	s := mustNew(t, cfg)
	sendN(s, 0, 2)
	eventually(t, "delivery", func() bool { return len(is.lines()) == 2 })
	if st := s.Stats(); st.Retries != 3 {
		t.Fatalf("retries %d", st.Retries)
	}
}

func TestBackoffGrowsWithJitterAndCap(t *testing.T) {
	s := &Stream{cfg: Config{RetryBase: 100 * time.Millisecond, RetryMax: time.Second}}
	for attempt, want := range []time.Duration{100, 200, 400, 800, 1000, 1000} {
		want *= time.Millisecond
		for i := 0; i < 50; i++ {
			d := s.backoff(attempt)
			if d < want/2 || d > want {
				t.Fatalf("attempt %d: %s outside [%s, %s]", attempt, d, want/2, want)
			}
		}
	}
	if parseRetryAfter("7") != 7*time.Second || parseRetryAfter("") != 0 || parseRetryAfter("99999") != maxRetryAfter {
		t.Fatal("Retry-After parsing")
	}
}

func hangingServer(t *testing.T) (*httptest.Server, func()) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	var once sync.Once
	stop := func() { once.Do(func() { close(release) }) }
	t.Cleanup(func() { stop(); srv.Close() })
	return srv, stop
}

func TestSendDoesNotBlockOnAHungIntake(t *testing.T) {
	srv, _ := hangingServer(t)
	cfg := testConfig(srv.URL, &syncBuffer{})
	cfg.MaxBatchLines = 10
	s := mustNew(t, cfg)
	start := time.Now()
	sendN(s, 0, 20000)
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("20000 sends took %s with the intake hung", elapsed)
	}
}

func TestMemoryCapDropsOldestWithoutSpool(t *testing.T) {
	gate := make(chan struct{})
	is := newIntakeServer(t, func(n int, _ Batch, w http.ResponseWriter) bool {
		if n == 0 {
			<-gate
			refuse(w, http.StatusServiceUnavailable, CodeUnavailable)
			return true
		}
		return false
	})
	diag := &syncBuffer{}
	cfg := testConfig(is.srv.URL, diag)
	cfg.MaxBatchLines = 10
	cfg.MaxQueueBytes = 10 * 1024
	s := mustNew(t, cfg)

	sendN(s, 0, 10)
	eventually(t, "the first batch in flight", func() bool { return is.callCount() == 1 })
	sendN(s, 10, 1000)
	st := s.Stats()
	if st.DroppedOverflow == 0 {
		t.Fatal("nothing dropped over the cap")
	}
	if st.QueuedBytes > cfg.MaxQueueBytes {
		t.Fatalf("queue holds %d bytes over the cap %d", st.QueuedBytes, cfg.MaxQueueBytes)
	}
	close(gate)
	dropped := st.DroppedOverflow
	eventually(t, "the notice", func() bool {
		for _, l := range is.lines() {
			if hasField(l, "logintake_dropped", strconv.FormatInt(dropped, 10)) {
				return true
			}
		}
		return false
	})
	lines := is.lines()
	if lines[0].Seq != 0 {
		t.Fatal("the in-flight batch was lost")
	}
	if last := lines[len(lines)-2]; last.Seq != 1009 {
		t.Fatalf("newest line kept should be seq 1009, got %d", last.Seq)
	}
	if !strings.Contains(diag.String(), "dropped") {
		t.Fatal("overflow not reported on diagnostics")
	}
}

func TestCloseFlushesWithoutWaitingForTheDelay(t *testing.T) {
	is := newIntakeServer(t, nil)
	cfg := testConfig(is.srv.URL, &syncBuffer{})
	cfg.MaxBatchDelay = time.Hour
	s := mustNew(t, cfg)
	sendN(s, 0, 5)
	if err := closeWithin(t, s, 2*time.Second); err != nil {
		t.Fatal(err)
	}
	if len(is.lines()) != 5 {
		t.Fatalf("delivered %d of 5", len(is.lines()))
	}
	s.Send(time.Now(), [][2]string{{"msg", "late"}})
	if st := s.Stats(); st.DroppedClosed != 1 {
		t.Fatalf("send after close: %+v", st)
	}
	if err := s.Close(context.Background()); err != nil {
		t.Fatal("second Close should be a no-op")
	}
}

func TestCloseWithoutSpoolReportsLoss(t *testing.T) {
	srv, _ := hangingServer(t)
	diag := &syncBuffer{}
	s := mustNew(t, testConfig(srv.URL, diag))
	sendN(s, 0, 4)
	err := closeWithin(t, s, 100*time.Millisecond)
	if err == nil {
		t.Fatal("Close lost lines without saying so")
	}
	if st := s.Stats(); st.DroppedClosed != 4 {
		t.Fatalf("stats: %+v", st)
	}
	if !strings.Contains(diag.String(), "dropped 4 lines on shutdown") {
		t.Fatalf("diagnostics: %q", diag.String())
	}
}

func spoolFiles(t *testing.T, dir string) []string {
	t.Helper()
	var names []string
	_ = filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			names = append(names, path)
		}
		return nil
	})
	return names
}

func TestSpoolOnCloseAndResumeAfterRestart(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "spool")
	srv, _ := hangingServer(t)
	cfg := testConfig(srv.URL, &syncBuffer{})
	cfg.SpoolDir = dir
	cfg.MaxBatchLines = 3
	first := mustNew(t, cfg)
	sendN(first, 0, 7)
	if err := closeWithin(t, first, 200*time.Millisecond); err != nil {
		t.Fatalf("spooling close lost lines: %v", err)
	}
	oldInstance := first.Instance()

	files := spoolFiles(t, dir)
	if len(files) == 0 {
		t.Fatal("nothing spooled")
	}
	assertMode(t, dir, 0o700)
	assertMode(t, filepath.Dir(files[0]), 0o700)
	for _, f := range files {
		assertMode(t, f, 0o600)
		data, _ := os.ReadFile(f)
		if strings.Contains(f, "secret") || bytes.Contains(data, []byte("secret-token")) {
			t.Fatal("token on disk")
		}
		zr, err := gzip.NewReader(bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		plain, _ := io.ReadAll(zr)
		if bytes.Contains(plain, []byte("secret-token")) {
			t.Fatal("token in a spooled body")
		}
	}

	is := newIntakeServer(t, nil)
	cfg2 := testConfig(is.srv.URL, &syncBuffer{})
	cfg2.SpoolDir = dir
	second := mustNew(t, cfg2)
	if second.Instance() == oldInstance {
		t.Fatal("restart reused the instance")
	}
	eventually(t, "the old lines", func() bool { return len(is.lines()) == 7 })
	for i, r := range is.batches() {
		if r.batch.Source.Instance != oldInstance {
			t.Fatalf("batch %d resent under instance %s", i, r.batch.Source.Instance)
		}
	}
	for i, l := range is.lines() {
		if l.Seq != int64(i) || l.TimeUnixNano != time.Unix(1700000000, int64(i)).UnixNano() {
			t.Fatalf("resent line %d: %+v", i, l)
		}
	}
	eventually(t, "the spool to empty", func() bool { st := second.Stats(); return st.SpoolFiles == 0 && st.SpoolBytes == 0 })
	if len(spoolFiles(t, dir)) != 0 {
		t.Fatal("delivered files left on disk")
	}
}

func assertMode(t *testing.T, path string, want os.FileMode) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != want {
		t.Fatalf("%s has mode %o, want %o", path, got, want)
	}
}

func TestCorruptSpoolFileIsSetAside(t *testing.T) {
	dir := t.TempDir()
	storeDir := filepath.Join(dir, storeDirName("store-a"))
	if err := os.MkdirAll(storeDir, 0o700); err != nil {
		t.Fatal(err)
	}
	src := Source{Host: "old-host", Service: "svc", Instance: "oldinstance"}
	good, _, err := encodeBatch("store-a", src, []Line{{Seq: 41, TimeUnixNano: 5, Fields: [][2]string{{"msg", "kept"}}}})
	if err != nil {
		t.Fatal(err)
	}
	half := good[:len(good)/2]
	write := func(name string, data []byte) {
		if err := os.WriteFile(filepath.Join(storeDir, name), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(fmt.Sprintf("%020d-oldinstance-%020d-1.json.gz", 1, 1), []byte("not gzip"))
	write(fmt.Sprintf("%020d-oldinstance-%020d-1.json.gz", 2, 2), half)
	other, _, _ := encodeBatch("store-b", src, []Line{{Seq: 1, TimeUnixNano: 5}})
	write(fmt.Sprintf("%020d-oldinstance-%020d-1.json.gz", 3, 3), other)
	write(fmt.Sprintf("%020d-oldinstance-%020d-1.json.gz", 4, 41), good)

	is := newIntakeServer(t, nil)
	cfg := testConfig(is.srv.URL, &syncBuffer{})
	cfg.SpoolDir = dir
	s := mustNew(t, cfg)
	eventually(t, "the good file", func() bool { return len(is.lines()) == 1 })
	b := is.batches()[0].batch
	if b.Source.Instance != "oldinstance" || b.Lines[0].Seq != 41 || b.Source.Host != "old-host" {
		t.Fatalf("resent %+v", b)
	}
	if st := s.Stats(); st.Quarantined != 3 {
		t.Fatalf("quarantined %d", st.Quarantined)
	}
	bad, _ := filepath.Glob(filepath.Join(storeDir, "*"+quarantineSuffix))
	if len(bad) != 3 {
		t.Fatalf("set-aside files: %v", bad)
	}
}

func TestSpillToSpoolWhenMemoryIsFullAndCapTheSpool(t *testing.T) {
	dir := t.TempDir()
	srv, release := hangingServer(t)
	_ = release
	cfg := testConfig(srv.URL, &syncBuffer{})
	cfg.SpoolDir = dir
	cfg.MaxBatchLines = 10
	cfg.MaxQueueBytes = 4 * 1024
	cfg.MaxSpoolBytes = 4 * 1024
	s := mustNew(t, cfg)
	// Paced so the spiller keeps up; a burst past twice the cap is dropped
	// instead, which TestMemoryCapDropsOldestWithoutSpool covers.
	for i := 0; i < 100; i++ {
		sendN(s, i*10, 10)
		eventually(t, "the spiller", func() bool { return s.Stats().QueuedBytes <= cfg.MaxQueueBytes })
	}
	st := s.Stats()
	if st.SpooledBatches < 50 {
		t.Fatalf("spilled only %d batches", st.SpooledBatches)
	}
	if st.SpoolBytes > cfg.MaxSpoolBytes || st.DroppedSpoolFull == 0 {
		t.Fatalf("spool cap not enforced: %+v", st)
	}
	if st.DroppedOverflow != 0 {
		t.Fatalf("paced sends overflowed: %+v", st)
	}
	eventually(t, "disk to match the stats", func() bool {
		var n int64
		for _, f := range spoolFiles(t, dir) {
			if strings.HasSuffix(f, spoolSuffix) {
				n++
			}
		}
		return n == s.Stats().SpoolFiles
	})
}

func TestNewRefusesBadConfigWithoutQuotingTheToken(t *testing.T) {
	base := testConfig("http://127.0.0.1:1", &syncBuffer{})
	for name, mutate := range map[string]func(*Config){
		"url":      func(c *Config) { c.URL = "ftp://x" },
		"creds":    func(c *Config) { c.URL = "http://u:p@x" },
		"token":    func(c *Config) { c.Token = "" },
		"store":    func(c *Config) { c.LogStoreID = "" },
		"host":     func(c *Config) { c.Host = "" },
		"service":  func(c *Config) { c.Service = "" },
		"instance": func(c *Config) { c.Instance = "../x" },
		"topic":    func(c *Config) { c.Topic = strings.Repeat("t", 256) },
	} {
		c := base
		mutate(&c)
		_, err := New(c)
		if err == nil {
			t.Fatalf("%s: accepted", name)
		}
		if strings.Contains(err.Error(), "secret") {
			t.Fatalf("%s: token in %q", name, err)
		}
	}
}

func TestDiagnosticsAreRateLimited(t *testing.T) {
	buf := &syncBuffer{}
	d := newDiagnostics(buf, "p: ", time.Minute)
	now := time.Unix(0, 0)
	d.now = func() time.Time { return now }
	d.limited("k", "first")
	d.limited("k", "second")
	d.limited("other", "third")
	now = now.Add(2 * time.Minute)
	d.limited("k", "fourth")
	out := buf.String()
	if strings.Contains(out, "second") || !strings.Contains(out, "fourth (1 similar suppressed)") || !strings.Contains(out, "third") {
		t.Fatalf("diagnostics: %q", out)
	}
}

func TestSpooledBatchSplitOnTooLargeKeepsItsInstance(t *testing.T) {
	dir := t.TempDir()
	storeDir := filepath.Join(dir, storeDirName("store-a"))
	if err := os.MkdirAll(storeDir, 0o700); err != nil {
		t.Fatal(err)
	}
	src := Source{Host: "old-host", Service: "svc", Instance: "oldinstance", Topic: "audit"}
	var lines []Line
	for i := 0; i < 4; i++ {
		lines = append(lines, Line{Seq: int64(10 + i), TimeUnixNano: int64(100 + i), Fields: [][2]string{{"i", strconv.Itoa(i)}}})
	}
	body, _, err := encodeBatch("store-a", src, lines)
	if err != nil {
		t.Fatal(err)
	}
	name := fmt.Sprintf("%020d-oldinstance-%020d-4%s", 1, 10, spoolSuffix)
	if err := os.WriteFile(filepath.Join(storeDir, name), body, 0o600); err != nil {
		t.Fatal(err)
	}
	is := newIntakeServer(t, func(_ int, b Batch, w http.ResponseWriter) bool {
		if len(b.Lines) > 1 {
			refuse(w, http.StatusRequestEntityTooLarge, CodeTooLarge)
			return true
		}
		return false
	})
	cfg := testConfig(is.srv.URL, &syncBuffer{})
	cfg.SpoolDir = dir
	s := mustNew(t, cfg)
	eventually(t, "four single-line requests", func() bool { return len(is.batches()) == 4 })
	for i, r := range is.batches() {
		if r.batch.Source.Instance != "oldinstance" || r.batch.Source.Host != "old-host" || r.batch.Source.Topic != "audit" {
			t.Fatalf("part %d sent under %+v", i, r.batch.Source)
		}
		if r.batch.Lines[0].Seq != int64(10+i) || r.batch.Lines[0].TimeUnixNano != int64(100+i) {
			t.Fatalf("part %d: %+v", i, r.batch.Lines[0])
		}
	}
	eventually(t, "the file to go", func() bool { return s.Stats().SpoolFiles == 0 })
	if _, err := os.Stat(filepath.Join(storeDir, name)); !os.IsNotExist(err) {
		t.Fatal("delivered spool file still on disk")
	}
}
