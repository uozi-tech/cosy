package sls

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// intake is an SLS stand-in that records the raw size of every PutLogs.
type intake struct {
	mu     sync.Mutex
	sizes  []int
	status atomic.Int32
}

func newIntake(t *testing.T) (*intake, *httptest.Server) {
	t.Helper()
	in := &intake{}
	in.status.Store(http.StatusOK)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		size, _ := strconv.Atoi(r.Header.Get("x-log-bodyrawsize"))
		in.mu.Lock()
		in.sizes = append(in.sizes, size)
		in.mu.Unlock()
		w.WriteHeader(int(in.status.Load()))
	}))
	t.Cleanup(srv.Close)
	return in, srv
}

func (in *intake) rawSizes() []int {
	in.mu.Lock()
	defer in.mu.Unlock()
	return append([]int(nil), in.sizes...)
}

func within(t *testing.T, d time.Duration, what string, f func()) {
	t.Helper()
	done := make(chan struct{})
	go func() { defer close(done); f() }()
	select {
	case <-done:
	case <-time.After(d):
		t.Fatalf("%s did not return within %s", what, d)
	}
}

func oneLog(value string) *Log {
	return &Log{Time: 1, Contents: []*LogContent{{Key: "msg", Value: value}}}
}

// The logger used to answer a failed delivery by logging it, into the very
// producer that had failed.
func TestProducerSurvivesALogFuncThatLogsThroughIt(t *testing.T) {
	in, srv := newIntake(t)
	in.status.Store(http.StatusForbidden)
	var producer *Producer
	producer, err := NewProducer(ProducerConfig{
		Endpoint: srv.URL,
		LogFunc: func(string, string, ...any) {
			for range 1000 {
				_ = producer.SendLog("", "store", "", "", oneLog("delivery failed"))
			}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	producer.Start()
	within(t, 20*time.Second, "SendLog", func() {
		var wg sync.WaitGroup
		for range 8 {
			wg.Go(func() {
				for range 30_000 {
					_ = producer.SendLog("", "store", "", "", oneLog("x"))
				}
			})
		}
		wg.Wait()
	})
	within(t, 20*time.Second, "SafeClose", producer.SafeClose)
}

func TestProducerKeepsEveryRequestUnderTheLimit(t *testing.T) {
	in, srv := newIntake(t)
	producer, err := NewProducer(ProducerConfig{Endpoint: srv.URL, MaxBatchDelay: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	const logs, size = 40, 1 << 20
	for range logs {
		if err := producer.SendLog("", "store", "", "", oneLog(strings.Repeat("x", size))); err != nil {
			t.Fatal(err)
		}
	}
	producer.Start()
	producer.SafeClose()

	total := 0
	for _, n := range in.rawSizes() {
		if n > 10_000_000 {
			t.Errorf("a request of %d bytes, over the 10 MB SLS accepts", n)
		}
		total += n
	}
	if total < logs*size {
		t.Errorf("%d bytes delivered of %d", total, logs*size)
	}
}

func TestProducerKeepsTheLogCountLimitWhileClosing(t *testing.T) {
	in, srv := newIntake(t)
	producer, err := NewProducer(ProducerConfig{Endpoint: srv.URL, MaxBatchSize: 10, MaxBatchDelay: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	for range 95 {
		if err := producer.SendLog("", "store", "", "", oneLog("x")); err != nil {
			t.Fatal(err)
		}
	}
	producer.Start()
	producer.SafeClose()
	if n := len(in.rawSizes()); n != 10 {
		t.Fatalf("95 logs in %d requests, want 10", n)
	}
}

func TestProducerSendLogRejectsClosedProducer(t *testing.T) {
	producer, err := NewProducer(ProducerConfig{})
	if err != nil {
		t.Fatal(err)
	}
	producer.SafeClose()
	producer.SafeClose()
	if err := producer.SendLog("project", "store", "", "", &Log{}); err == nil {
		t.Fatal("expected closed producer error")
	}
}
