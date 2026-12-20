package sls

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

type dropReport struct {
	dropped, total int64
	cause          error
}

type dropReports struct {
	mu   sync.Mutex
	list []dropReport
}

func (r *dropReports) log(_, _ string, keyvals ...any) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.list = append(r.list, dropReport{keyvals[1].(int64), keyvals[3].(int64), keyvals[5].(error)})
}

func (r *dropReports) all() []dropReport {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]dropReport(nil), r.list...)
}

func TestProducerCountsWhatItDrops(t *testing.T) {
	producer, err := NewProducer(ProducerConfig{MaxQueueBytes: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	half := strings.Repeat("x", 500_000)
	for range 2 {
		if err := producer.SendLog("", "store", "", "", oneLog(half)); err != nil {
			t.Fatal(err)
		}
	}
	if err := producer.SendLog("", "store", "", "", oneLog(half)); !errors.Is(err, ErrQueueFull) {
		t.Errorf("over the byte limit: %v", err)
	}
	if err := producer.SendLog("", "store", "", "", oneLog("fits")); err != nil {
		t.Errorf("a small log that still fits: %v", err)
	}
	if err := producer.SendLog("", "store", "", "", oneLog(strings.Repeat("x", maxRequestBytes))); !errors.Is(err, ErrLogTooLarge) {
		t.Errorf("a log larger than a request: %v", err)
	}
	if n := producer.Dropped(); n != 2 {
		t.Errorf("%d dropped, want 2", n)
	}
}

func TestProducerReportsDroppedLogsOnce(t *testing.T) {
	in, srv := newIntake(t)
	in.status.Store(http.StatusForbidden)
	reports := &dropReports{}
	producer, err := NewProducer(ProducerConfig{Endpoint: srv.URL, MaxBatchDelay: 5 * time.Millisecond, LogFunc: reports.log})
	if err != nil {
		t.Fatal(err)
	}
	producer.Start()
	const logs = 50
	for range logs {
		if err := producer.SendLog("", "store", "", "", oneLog("x")); err != nil {
			t.Fatal(err)
		}
		time.Sleep(2 * time.Millisecond)
	}
	if n := len(reports.all()); n != 1 {
		t.Errorf("%d reports while requests keep failing, want 1", n)
	}
	producer.SafeClose()

	list := reports.all()
	var sum int64
	for _, r := range list {
		sum += r.dropped
	}
	var slsErr *Error
	last := list[len(list)-1]
	if sum != logs || last.total != logs || !errors.As(last.cause, &slsErr) || slsErr.HTTPCode != http.StatusForbidden {
		t.Errorf("reports do not add up to %d logs refused with 403: %+v", logs, list)
	}
}

func TestProducerCloseEndsWithItsContext(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-release }))
	defer srv.Close()
	defer close(release)
	reports := &dropReports{}
	producer, err := NewProducer(ProducerConfig{Endpoint: srv.URL, MaxBatchSize: 1, LogFunc: reports.log})
	if err != nil {
		t.Fatal(err)
	}
	producer.Start()
	for range 5 {
		if err := producer.SendLog("", "store", "", "", oneLog("x")); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	within(t, 5*time.Second, "Close", func() { err = producer.Close(ctx) })
	if err == nil || producer.Dropped() != 5 || len(reports.all()) == 0 {
		t.Errorf("err=%v dropped=%d reports=%v", err, producer.Dropped(), reports.all())
	}
}

func TestLogSizeIsAnUpperBound(t *testing.T) {
	long := &Log{Time: 1<<32 - 1, TimeNs: 999_999_999}
	for range 300 {
		long.Contents = append(long.Contents, &LogContent{Key: "key", Value: strings.Repeat("v", 300)})
	}
	for _, l := range []*Log{{}, oneLog(""), oneLog(strings.Repeat("x", 1<<21)), long} {
		if size, encoded := logSize(l), len(MarshalLogGroup(&LogGroup{Logs: []*Log{l}})); size < int64(encoded) {
			t.Errorf("logSize %d, encoded %d", size, encoded)
		}
	}
}
