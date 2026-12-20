package logintake

import (
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestOneInvalidLineDoesNotCostTheBatch(t *testing.T) {
	for _, bad := range [][]int64{{437}, {0, 999}, {3, 500, 501}} {
		is := newIntakeServer(t, func(_ int, b Batch, w http.ResponseWriter) bool {
			for _, l := range b.Lines {
				for _, seq := range bad {
					if l.Seq == seq {
						refuse(w, http.StatusBadRequest, CodeInvalidBatch)
						return true
					}
				}
			}
			return false
		})
		cfg := testConfig(is.srv.URL, &syncBuffer{})
		cfg.MaxBatchDelay = time.Hour
		s := mustNew(t, cfg)
		sendN(s, 0, 1000)
		if err := closeWithin(t, s, 10*time.Second); err != nil {
			t.Fatal(err)
		}
		if st := s.Stats(); st.SentLines != int64(1000-len(bad)) || st.DroppedInvalid != int64(len(bad)) {
			t.Errorf("bad lines %v: %+v", bad, st)
		}
		last := int64(-1)
		for _, l := range is.lines() {
			if l.Seq <= last {
				t.Fatalf("seq %d after %d", l.Seq, last)
			}
			last = l.Seq
		}
	}
}

func TestARefusedConfigurationIsNotHammered(t *testing.T) {
	is := newIntakeServer(t, func(_ int, _ Batch, w http.ResponseWriter) bool {
		refuse(w, http.StatusBadRequest, CodeInvalidBatch)
		return true
	})
	cfg := testConfig(is.srv.URL, &syncBuffer{})
	cfg.MaxBatchDelay = time.Hour
	s := mustNew(t, cfg)
	sendN(s, 0, 1000)
	_ = closeWithin(t, s, 10*time.Second)
	if n := is.callCount(); n > 100 {
		t.Errorf("%d requests for one batch that is always refused", n)
	}
	if st := s.Stats(); st.DroppedInvalid != 1000 {
		t.Errorf("%+v", st)
	}
}

type panickingTransport struct{ panics atomic.Int32 }

func (p *panickingTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if p.panics.Add(-1) >= 0 {
		panic("transport")
	}
	return http.DefaultTransport.RoundTrip(r)
}

func TestSenderStartsAgainAfterAPanic(t *testing.T) {
	is := newIntakeServer(t, nil)
	diag := &syncBuffer{}
	cfg := testConfig(is.srv.URL, diag)
	cfg.MaxBatchLines = 5
	transport := &panickingTransport{}
	transport.panics.Store(2)
	cfg.HTTPClient = &http.Client{Transport: transport}
	s := mustNew(t, cfg)
	sendN(s, 0, 20)
	eventually(t, "the batches after the panics", func() bool { return s.Stats().SentLines >= 10 })
	if st := s.Stats(); st.DroppedInvalid != 10 {
		t.Errorf("%+v", st)
	}
	if !strings.Contains(diag.String(), "panicked") {
		t.Errorf("diagnostics: %q", diag.String())
	}
}

func TestASpoolFileThatPanicsIsSetAside(t *testing.T) {
	dir := t.TempDir()
	srv, _ := hangingServer(t)
	cfg := testConfig(srv.URL, &syncBuffer{})
	cfg.SpoolDir = dir
	first := mustNew(t, cfg)
	sendN(first, 0, 3)
	_ = closeWithin(t, first, 100*time.Millisecond)
	if files := spoolFiles(t, dir); len(files) != 1 {
		t.Fatalf("%v", files)
	}

	is := newIntakeServer(t, nil)
	cfg = testConfig(is.srv.URL, &syncBuffer{})
	cfg.SpoolDir = dir
	transport := &panickingTransport{}
	transport.panics.Store(1)
	cfg.HTTPClient = &http.Client{Transport: transport}
	second := mustNew(t, cfg)
	eventually(t, "the quarantine", func() bool { return second.Stats().Quarantined == 1 })
	sendN(second, 0, 1)
	eventually(t, "delivery", func() bool { return len(is.lines()) == 1 })
	if files := spoolFiles(t, dir); len(files) != 1 || filepath.Ext(files[0]) != quarantineSuffix {
		t.Errorf("%v", files)
	}
}

type panickingWriter struct{}

func (panickingWriter) Write([]byte) (int, error) { panic("diagnostics") }

func TestABrokenDiagnosticsWriterDoesNotStopTheSender(t *testing.T) {
	is := newIntakeServer(t, func(n int, _ Batch, w http.ResponseWriter) bool {
		if n == 0 {
			refuse(w, http.StatusServiceUnavailable, CodeNotReady)
		}
		return n == 0
	})
	s := mustNew(t, testConfig(is.srv.URL, panickingWriter{}))
	sendN(s, 0, 1)
	eventually(t, "delivery", func() bool { return len(is.lines()) == 1 })
}

func TestPlainHTTPIsPointedOut(t *testing.T) {
	for url, want := range map[string]bool{
		"http://log-store.example.com":  true,
		"http://10.0.0.8:9000/base":     true,
		"https://log-store.example.com": false,
		"http://127.0.0.1:9000":         false,
		"http://[::1]:9000":             false,
		"http://localhost:9000":         false,
	} {
		diag := &syncBuffer{}
		s, err := New(testConfig(url, diag))
		if err != nil {
			t.Fatal(err)
		}
		_ = closeWithin(t, s, time.Second)
		if got := strings.Contains(diag.String(), "unencrypted"); got != want || strings.Contains(diag.String(), testToken) {
			t.Errorf("%s: %q", url, diag.String())
		}
	}
}

func TestDiagnosticsStayOnOneLine(t *testing.T) {
	diag := &syncBuffer{}
	is := newIntakeServer(t, func(_ int, _ Batch, w http.ResponseWriter) bool {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = fmt.Fprint(w, `{"code":"x","message":"a\n2026-12-20 forged\u001b[2K"}`)
		return true
	})
	s := mustNew(t, testConfig(is.srv.URL, diag))
	sendN(s, 0, 1)
	eventually(t, "the drop", func() bool { return s.Stats().DroppedInvalid == 1 })
	if out := diag.String(); strings.Count(out, "\n") != 1 || strings.Contains(out, "\x1b") {
		t.Errorf("%q", out)
	}
}

func TestSpillerStartsAgainAfterAPanic(t *testing.T) {
	srv, _ := hangingServer(t)
	diag := &syncBuffer{}
	cfg := testConfig(srv.URL, diag)
	cfg.SpoolDir = t.TempDir()
	cfg.MaxBatchLines = 10
	cfg.MaxQueueBytes = 4 * 1024
	s := mustNew(t, cfg)

	// Without its stream every write of the spool panics.
	setStream := func(stream *Stream) {
		s.spool.mu.Lock()
		defer s.spool.mu.Unlock()
		s.spool.stream = stream
	}
	setStream(nil)
	sendN(s, 0, 100)
	eventually(t, "the loss", func() bool { return s.Stats().DroppedSpoolFull > 0 })
	eventually(t, "the memory limit", func() bool { return s.Stats().QueuedBytes <= cfg.MaxQueueBytes })
	if !strings.Contains(diag.String(), "spooling panicked") {
		t.Errorf("diagnostics: %q", diag.String())
	}

	setStream(s)
	sendN(s, 100, 100)
	eventually(t, "a spooled batch", func() bool { return s.Stats().SpooledBatches > 0 })
}
