package sls

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"
)

// maxRequestBytes is the raw size of one request: SLS accepts 10 MB, the rest
// is room for the topic, the source and the tags.
const maxRequestBytes = 10_000_000 - 64<<10

// dropReportInterval is how often LogFunc hears about dropped logs.
const dropReportInterval = 10 * time.Second

var (
	// ErrQueueFull is returned for a log that was dropped because the queue was full.
	ErrQueueFull = errors.New("sls producer: queue full")
	// ErrLogTooLarge is returned for a log that is larger than a request may be.
	ErrLogTooLarge = errors.New("sls producer: log larger than a request may be")
	// ErrProducerClosed is returned for a log sent after Close.
	ErrProducerClosed = errors.New("sls producer: closed")
)

// ProducerConfig configures the batch log producer.
type ProducerConfig struct {
	Endpoint    string
	Credentials Credentials
	LogTags     []*LogTag
	// LogFunc is told, at most every 10 seconds, how many logs were dropped
	// and why. It must not send logs through this producer.
	LogFunc LogFunc

	MaxBatchSize  int           // logs per flush, default 4096
	MaxBatchBytes int64         // raw bytes per flush, default 5 MiB, at most what SLS accepts
	MaxBatchDelay time.Duration // max time before flush, default 200ms
	MaxQueueBytes int64         // raw bytes held in memory, default 100 MiB
	MaxRetries    int           // retry on 500/502/503, default 3
}

func (c *ProducerConfig) defaults() {
	if c.MaxBatchSize <= 0 {
		c.MaxBatchSize = 4096
	}
	if c.MaxBatchBytes <= 0 {
		c.MaxBatchBytes = 5 << 20
	}
	c.MaxBatchBytes = min(c.MaxBatchBytes, maxRequestBytes)
	if c.MaxBatchDelay <= 0 {
		c.MaxBatchDelay = 200 * time.Millisecond
	}
	if c.MaxQueueBytes <= 0 {
		c.MaxQueueBytes = 100 << 20
	}
	if c.MaxRetries <= 0 {
		c.MaxRetries = 3
	}
}

// batchKey groups logs destined for the same endpoint.
type batchKey struct {
	project  string
	logstore string
	topic    string
	source   string
}

type logEntry struct {
	key  batchKey
	log  *Log
	size int64
}

type batch struct {
	key   batchKey
	logs  []*Log
	bytes int64
}

// Producer is an asynchronous, batched SLS log producer.
type Producer struct {
	config ProducerConfig
	client *Client
	ch     chan logEntry
	quit   chan struct{}
	wg     sync.WaitGroup
	state  sync.RWMutex
	closed bool

	// stopCtx ends the requests in flight when Close runs out of time.
	stopCtx context.Context
	stop    context.CancelFunc

	queuedBytes atomic.Int64
	dropped     atomic.Int64
	dropCause   atomic.Pointer[error]
	// reported and reportedAt are owned by the flush goroutine.
	reported   int64
	reportedAt time.Time
}

// NewProducer creates a new Producer. Call Start() to begin processing.
func NewProducer(config ProducerConfig) (*Producer, error) {
	config.defaults()
	stopCtx, stop := context.WithCancel(context.Background())
	return &Producer{
		config:  config,
		client:  NewClient(config.Endpoint, config.Credentials),
		ch:      make(chan logEntry, 65536),
		quit:    make(chan struct{}),
		stopCtx: stopCtx,
		stop:    stop,
	}, nil
}

// Start launches the background flush goroutine.
func (p *Producer) Start() {
	p.wg.Add(1)
	go p.loop()
}

// SendLog enqueues a log for async batched delivery and returns at once. The
// error says that the log was dropped, and why; Dropped counts it.
func (p *Producer) SendLog(project, logstore, topic, source string, l *Log) error {
	size := logSize(l)
	if size > maxRequestBytes {
		return p.drop(1, ErrLogTooLarge)
	}
	p.state.RLock()
	defer p.state.RUnlock()
	if p.closed {
		return p.drop(1, ErrProducerClosed)
	}
	if p.queuedBytes.Add(size) <= p.config.MaxQueueBytes {
		select {
		case p.ch <- logEntry{batchKey{project, logstore, topic, source}, l, size}:
			return nil
		default:
		}
	}
	p.queuedBytes.Add(-size)
	return p.drop(1, ErrQueueFull)
}

// Dropped returns how many logs were not delivered: refused by SendLog,
// refused by SLS, or left over when Close ran out of time.
func (p *Producer) Dropped() int64 {
	return p.dropped.Load()
}

func (p *Producer) drop(logs int, cause error) error {
	p.dropCause.Store(&cause)
	p.dropped.Add(int64(logs))
	return cause
}

// SafeClose signals shutdown, flushes remaining logs and blocks until done.
// With SLS out of reach that can take minutes; Close has a time limit.
func (p *Producer) SafeClose() {
	_ = p.Close(context.Background())
}

// Close stops accepting logs and sends the queued ones until ctx ends; what is
// left then is dropped. The error reports how many logs closing has lost.
func (p *Producer) Close(ctx context.Context) error {
	defer p.stop()
	before := p.Dropped()
	p.state.Lock()
	if !p.closed {
		p.closed = true
		close(p.quit)
	}
	p.state.Unlock()

	flushed := make(chan struct{})
	go func() {
		p.wg.Wait()
		close(flushed)
	}()
	select {
	case <-flushed:
	case <-ctx.Done():
		p.stop()
		<-flushed
	}
	if lost := p.Dropped() - before; lost > 0 {
		return fmt.Errorf("sls producer: %d logs dropped on close", lost)
	}
	return nil
}

func (p *Producer) loop() {
	defer p.wg.Done()

	ticker := time.NewTicker(p.config.MaxBatchDelay)
	defer ticker.Stop()

	batches := make(map[batchKey]*batch)

	flush := func() {
		for key, b := range batches {
			p.send(b)
			delete(batches, key)
		}
	}

	add := func(entry logEntry) {
		b := batches[entry.key]
		if b != nil && b.bytes+entry.size > p.config.MaxBatchBytes {
			p.send(b)
			b = nil
		}
		if b == nil {
			b = &batch{key: entry.key}
			batches[entry.key] = b
		}
		b.logs = append(b.logs, entry.log)
		b.bytes += entry.size
		if len(b.logs) >= p.config.MaxBatchSize || b.bytes >= p.config.MaxBatchBytes {
			p.send(b)
			delete(batches, entry.key)
		}
	}

	for {
		select {
		case entry := <-p.ch:
			add(entry)

		case <-ticker.C:
			flush()
			if time.Since(p.reportedAt) >= dropReportInterval {
				p.reportDropped()
			}

		case <-p.quit:
			// SendLog refuses new entries by now, so the queue runs empty.
			for len(p.ch) > 0 {
				add(<-p.ch)
			}
			flush()
			p.reportDropped()
			return
		}
	}
}

func (p *Producer) send(b *batch) {
	defer p.queuedBytes.Add(-b.bytes)
	lg := &LogGroup{
		Logs:    b.logs,
		Topic:   b.key.topic,
		Source:  b.key.source,
		LogTags: p.config.LogTags,
	}

	for attempt := 0; ; attempt++ {
		err := p.client.PutLogsContext(p.stopCtx, b.key.project, b.key.logstore, lg)
		if err == nil {
			return
		}
		if attempt >= p.config.MaxRetries || !isServerError(err) || !p.sleep(time.Duration(attempt+1)*200*time.Millisecond) {
			_ = p.drop(len(b.logs), err)
			return
		}
	}
}

func isServerError(err error) bool {
	var slsErr *Error
	return errors.As(err, &slsErr) &&
		(slsErr.HTTPCode == 500 || slsErr.HTTPCode == 502 || slsErr.HTTPCode == 503)
}

// sleep reports whether d has passed before the producer was stopped.
func (p *Producer) sleep(d time.Duration) bool {
	select {
	case <-time.After(d):
		return true
	case <-p.stopCtx.Done():
		return false
	}
}

func (p *Producer) reportDropped() {
	total := p.Dropped()
	if total == p.reported || p.config.LogFunc == nil {
		return
	}
	p.config.LogFunc("error", "sls producer dropped logs",
		"dropped", total-p.reported, "total", total, "error", *p.dropCause.Load())
	p.reported, p.reportedAt = total, time.Now()
}

// logSize is an upper bound of the encoded size of l: the tags and lengths of
// a content take at most 18 bytes, those of the log itself 24.
func logSize(l *Log) int64 {
	n := 24
	for _, c := range l.Contents {
		n += len(c.Key) + len(c.Value) + 18
	}
	return int64(n)
}
