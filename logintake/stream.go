package logintake

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"
)

// Defaults for the zero values of Config.
const (
	DefaultMaxBatchLines       = 1000
	DefaultMaxBatchBytes       = 2 << 20
	DefaultMaxBatchDelay       = time.Second
	DefaultMaxQueueBytes       = 32 << 20
	DefaultMaxSpoolBytes       = 512 << 20
	DefaultRequestTimeout      = 30 * time.Second
	DefaultRetryBase           = 500 * time.Millisecond
	DefaultRetryMax            = 30 * time.Second
	DefaultAuthRetry           = time.Minute
	DefaultDiagnosticsInterval = 30 * time.Second
)

// wireLimit and rawLimit keep a margin under the receiver's MaxWireBytes and
// MaxBodyBytes: an encoded batch over either is split before it is sent
// rather than answered 413 after the upload.
const (
	wireLimit = MaxWireBytes - 1<<20
	rawLimit  = MaxBodyBytes - 16<<20
	// maxIDChars is the receiver's bound on the store ID and every source
	// string; a batch over it is refused whole, so New refuses it first.
	maxIDChars = 255
	maxTags    = 16
)

// Config describes one stream: one log store, one sending process.
type Config struct {
	// URL is the log-store base address; Path is appended to it.
	URL string
	// Token goes only into the Authorization header.
	Token      string
	LogStoreID string

	Host    string
	Service string
	Version string
	Topic   string
	Tags    [][2]string
	// Instance names this process; empty generates one with NewInstance.
	// Streams of one process may share it: seq is counted per store.
	Instance string

	// SpoolDir enables spooling. Each store gets its own subdirectory.
	SpoolDir      string
	MaxQueueBytes int64
	MaxSpoolBytes int64

	MaxBatchLines  int
	MaxBatchBytes  int
	MaxBatchDelay  time.Duration
	RequestTimeout time.Duration
	RetryBase      time.Duration
	RetryMax       time.Duration
	AuthRetry      time.Duration

	HTTPClient *http.Client
	// Diagnostics receives the sender's own messages; nil means os.Stderr.
	// It must not be a writer that logs through a cosy logger feeding this
	// stream.
	Diagnostics         io.Writer
	DiagnosticsInterval time.Duration
}

// Stats is a snapshot of a stream's counters. Dropped lines are counted by
// reason; SpoolFiles and SpoolBytes include files a previous instance left.
type Stats struct {
	LogStoreID string
	Instance   string

	SentLines   int64
	SentBatches int64
	Retries     int64

	DroppedOverflow  int64 // memory cap reached without a spool, or the spool fell behind
	DroppedInvalid   int64 // answered 400, could not be encoded, or made the sender panic
	DroppedTooLarge  int64 // a single line over the receiver's size limit
	DroppedSpoolFull int64 // evicted from, or never written to, a full spool
	DroppedClosed    int64 // sent after Close, or left at Close without a spool

	QueuedLines int64
	QueuedBytes int64

	SpoolFiles     int64
	SpoolBytes     int64
	SpooledBatches int64
	Quarantined    int64
}

// Dropped sums the dropped lines over every reason.
func (s Stats) Dropped() int64 {
	return s.DroppedOverflow + s.DroppedInvalid + s.DroppedTooLarge + s.DroppedSpoolFull + s.DroppedClosed
}

type memBatch struct {
	lines []Line
	bytes int64
}

// Stream delivers the lines of one log store: one goroutine sends, one
// request at a time, so seq order on the wire follows the order of Send
// except where a spooled batch is sent ahead of a newer one in memory.
type Stream struct {
	cfg      Config
	endpoint string
	source   Source
	client   *http.Client
	diag     *diagnostics
	spool    *spool

	mu           sync.Mutex
	nextSeq      int64
	pending      []Line
	pendingBytes int64
	pendingSince time.Time
	queue        []memBatch
	queueBytes   int64
	queueLines   int64
	closed       bool
	unnoticed    int64
	leftover     *job

	wake        chan struct{}
	spillWake   chan struct{}
	closing     chan struct{}
	stopCtx     context.Context
	stop        context.CancelFunc
	workerDone  chan struct{}
	spillerDone chan struct{}
	closeOnce   sync.Once
	closeErr    error

	// sawClosing is owned by the worker goroutine.
	sawClosing bool

	sentLines, sentBatches, retries                    atomic.Int64
	dropOverflow, dropInvalid, dropTooLarge, dropSpool atomic.Int64
	dropClosed, spooledBatches, quarantined            atomic.Int64
}

var instancePattern = regexp.MustCompile(`^[A-Za-z0-9_]{1,64}$`)

// NewInstance returns a random process identifier.
func NewInstance() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return strconv.FormatInt(time.Now().UnixNano(), 36)
	}
	return hex.EncodeToString(b[:])
}

func (c *Config) applyDefaults() {
	if c.Instance == "" {
		c.Instance = NewInstance()
	}
	if c.MaxBatchLines <= 0 {
		c.MaxBatchLines = DefaultMaxBatchLines
	}
	c.MaxBatchLines = min(c.MaxBatchLines, MaxLines)
	if c.MaxBatchBytes <= 0 {
		c.MaxBatchBytes = DefaultMaxBatchBytes
	}
	if c.MaxBatchDelay <= 0 {
		c.MaxBatchDelay = DefaultMaxBatchDelay
	}
	if c.MaxQueueBytes <= 0 {
		c.MaxQueueBytes = DefaultMaxQueueBytes
	}
	if c.MaxSpoolBytes <= 0 {
		c.MaxSpoolBytes = DefaultMaxSpoolBytes
	}
	if c.RequestTimeout <= 0 {
		c.RequestTimeout = DefaultRequestTimeout
	}
	if c.RetryBase <= 0 {
		c.RetryBase = DefaultRetryBase
	}
	if c.RetryMax <= 0 {
		c.RetryMax = DefaultRetryMax
	}
	if c.AuthRetry <= 0 {
		c.AuthRetry = DefaultAuthRetry
	}
	if c.DiagnosticsInterval <= 0 {
		c.DiagnosticsInterval = DefaultDiagnosticsInterval
	}
	if c.Diagnostics == nil {
		c.Diagnostics = os.Stderr
	}
}

// validate refuses what the receiver would refuse for every batch, so a
// misconfiguration fails at start instead of dropping each batch as 400.
// Its errors never quote the token.
func (c *Config) validate() (string, error) {
	u, err := url.Parse(c.URL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", errors.New("logintake: URL must be an http(s) base address")
	}
	if u.User != nil {
		return "", errors.New("logintake: URL must not carry credentials")
	}
	endpoint := strings.TrimSuffix(u.String(), "/") + Path
	switch {
	case c.Token == "":
		return "", errors.New("logintake: token required")
	case c.LogStoreID == "":
		return "", errors.New("logintake: log store ID required")
	case c.Host == "":
		return "", errors.New("logintake: host required")
	case c.Service == "":
		return "", errors.New("logintake: service required")
	case !instancePattern.MatchString(c.Instance):
		return "", errors.New("logintake: instance must be 1 to 64 letters, digits or underscores")
	case len(c.Tags) > maxTags:
		return "", fmt.Errorf("logintake: at most %d tags", maxTags)
	}
	for name, v := range map[string]string{
		"log store ID": c.LogStoreID, "host": c.Host, "service": c.Service,
		"version": c.Version, "topic": c.Topic,
	} {
		if utf8.RuneCountInString(v) > maxIDChars {
			return "", fmt.Errorf("logintake: %s longer than %d characters", name, maxIDChars)
		}
	}
	return endpoint, nil
}

// New starts a stream. A spool directory that cannot be used is reported on
// the diagnostics writer and the stream runs without one.
func New(cfg Config) (*Stream, error) {
	cfg.applyDefaults()
	endpoint, err := cfg.validate()
	if err != nil {
		return nil, err
	}
	client := cfg.HTTPClient
	if client == nil {
		client = &http.Client{
			// A redirect would turn the POST into a GET and drop the body;
			// it is reported as a configuration problem instead.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		}
	}
	stopCtx, stop := context.WithCancel(context.Background())
	s := &Stream{
		cfg:      cfg,
		endpoint: endpoint,
		source: Source{
			Host: cfg.Host, Service: cfg.Service, Instance: cfg.Instance,
			Version: cfg.Version, Topic: cfg.Topic, Tags: cfg.Tags,
		},
		client:      client,
		diag:        newDiagnostics(cfg.Diagnostics, "cosy logintake store="+cfg.LogStoreID+": ", cfg.DiagnosticsInterval),
		wake:        make(chan struct{}, 1),
		spillWake:   make(chan struct{}, 1),
		closing:     make(chan struct{}),
		stopCtx:     stopCtx,
		stop:        stop,
		workerDone:  make(chan struct{}),
		spillerDone: make(chan struct{}),
	}
	if cfg.SpoolDir != "" {
		sp, err := openSpool(cfg.SpoolDir, cfg.LogStoreID, cfg.MaxSpoolBytes, s)
		if err != nil {
			s.diag.always("spool disabled: %v", err)
		} else {
			s.spool = sp
		}
	}
	if plainHTTP(endpoint) {
		s.diag.always("URL is plain http: the token and every record travel unencrypted; use https unless you trust the network in between")
	}
	go s.run()
	go s.spiller()
	return s, nil
}

// plainHTTP reports whether requests leave this host without TLS.
func plainHTTP(endpoint string) bool {
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme != "http" || u.Hostname() == "localhost" {
		return false
	}
	ip := net.ParseIP(u.Hostname())
	return ip == nil || !ip.IsLoopback()
}

// Instance returns the identifier this stream sends under.
func (s *Stream) Instance() string { return s.source.Instance }

// LogStoreID returns the store this stream writes.
func (s *Stream) LogStoreID() string { return s.cfg.LogStoreID }

func notify(ch chan struct{}) {
	select {
	case ch <- struct{}{}:
	default:
	}
}

func lineBytes(fields [][2]string) int64 {
	n := int64(48)
	for _, f := range fields {
		n += int64(len(f[0]) + len(f[1]) + 8)
	}
	return n
}

// Send queues one line and returns at once; it never blocks on the network
// or the disk and never panics. The stream keeps fields: the caller must not
// change them afterwards.
func (s *Stream) Send(t time.Time, fields [][2]string) {
	defer func() {
		if r := recover(); r != nil {
			s.diag.limited("panic", "recovered from a panic in Send: %v", r)
		}
	}()
	nanos := t.UnixNano()
	if t.IsZero() || nanos <= 0 {
		// The receiver refuses a whole batch for one non-positive time.
		nanos = time.Now().UnixNano()
	}
	size := lineBytes(fields)

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		s.dropClosed.Add(1)
		return
	}
	wake := s.appendLocked(nanos, fields, size)
	spill, dropped := s.enforceCapLocked()
	s.mu.Unlock()

	if wake {
		notify(s.wake)
	}
	if spill {
		notify(s.spillWake)
	}
	if dropped > 0 {
		s.diag.limited("overflow", "memory queue over %d bytes, dropped %d oldest lines", s.cfg.MaxQueueBytes, dropped)
	}
}

func (s *Stream) appendLocked(nanos int64, fields [][2]string, size int64) (wake bool) {
	s.pending = append(s.pending, Line{Seq: s.nextSeq, TimeUnixNano: nanos, Fields: fields})
	s.nextSeq++
	s.pendingBytes += size
	if len(s.pending) == 1 {
		s.pendingSince = time.Now()
		wake = true
	}
	if len(s.pending) >= s.cfg.MaxBatchLines || s.pendingBytes >= int64(s.cfg.MaxBatchBytes) {
		s.sealLocked()
		wake = true
	}
	return wake
}

func (s *Stream) sealLocked() {
	if len(s.pending) == 0 {
		return
	}
	s.queue = append(s.queue, memBatch{lines: s.pending, bytes: s.pendingBytes})
	s.queueBytes += s.pendingBytes
	s.queueLines += int64(len(s.pending))
	s.pending, s.pendingBytes = nil, 0
}

func (s *Stream) popLocked() memBatch {
	b := s.queue[0]
	s.queue[0] = memBatch{}
	s.queue = s.queue[1:]
	s.queueBytes -= b.bytes
	s.queueLines -= int64(len(b.lines))
	return b
}

// enforceCapLocked keeps memory under MaxQueueBytes. With a spool the
// spiller moves the oldest batches to disk; only when it falls a full cap
// behind are batches dropped, so a stalled disk cannot grow memory without
// bound either.
func (s *Stream) enforceCapLocked() (spill bool, dropped int64) {
	limit := s.cfg.MaxQueueBytes
	total := s.pendingBytes + s.queueBytes
	if total <= limit {
		return false, 0
	}
	hard := limit
	if s.spool != nil {
		spill = true
		hard = 2 * limit
	}
	for s.pendingBytes+s.queueBytes > hard && len(s.queue) > 0 {
		dropped += int64(len(s.popLocked().lines))
	}
	if s.pendingBytes > hard {
		dropped += int64(len(s.pending))
		s.pending, s.pendingBytes = nil, 0
	}
	if dropped > 0 {
		s.dropOverflow.Add(dropped)
		s.unnoticed += dropped
	}
	return spill, dropped
}

// noteDropped records lines lost outside Send so the next delivery reports
// them in-band.
func (s *Stream) noteDropped(counter *atomic.Int64, n int64) {
	if n <= 0 {
		return
	}
	counter.Add(n)
	s.mu.Lock()
	s.unnoticed += n
	s.mu.Unlock()
}

// queueNotice adds one line saying how many lines were lost since the last
// notice. It goes into the same stream, so the gap is visible where the
// lines would have been.
func (s *Stream) queueNotice() {
	s.mu.Lock()
	n := s.unnoticed
	if n == 0 || s.closed {
		s.mu.Unlock()
		return
	}
	s.unnoticed = 0
	fields := [][2]string{
		{"level", "warn"},
		{"msg", fmt.Sprintf("log intake dropped %d lines before this one; the sender's stderr has the reasons", n)},
		{"logintake_dropped", strconv.FormatInt(n, 10)},
	}
	wake := s.appendLocked(time.Now().UnixNano(), fields, lineBytes(fields))
	s.mu.Unlock()
	if wake {
		notify(s.wake)
	}
}

// Stats returns the current counters.
func (s *Stream) Stats() Stats {
	st := Stats{
		LogStoreID:       s.cfg.LogStoreID,
		Instance:         s.source.Instance,
		SentLines:        s.sentLines.Load(),
		SentBatches:      s.sentBatches.Load(),
		Retries:          s.retries.Load(),
		DroppedOverflow:  s.dropOverflow.Load(),
		DroppedInvalid:   s.dropInvalid.Load(),
		DroppedTooLarge:  s.dropTooLarge.Load(),
		DroppedSpoolFull: s.dropSpool.Load(),
		DroppedClosed:    s.dropClosed.Load(),
		SpooledBatches:   s.spooledBatches.Load(),
		Quarantined:      s.quarantined.Load(),
	}
	s.mu.Lock()
	st.QueuedLines = s.queueLines + int64(len(s.pending))
	st.QueuedBytes = s.queueBytes + s.pendingBytes
	s.mu.Unlock()
	if s.spool != nil {
		st.SpoolFiles, st.SpoolBytes = s.spool.usage()
	}
	return st
}

// Close stops accepting lines and keeps sending until everything held in
// memory is delivered or ctx ends. What is left then is spooled, or dropped
// and reported when there is no spool. Spooled files of earlier instances
// stay for the next start. Close is idempotent; the error reports lines
// lost.
func (s *Stream) Close(ctx context.Context) error {
	s.closeOnce.Do(func() { s.closeErr = s.close(ctx) })
	return s.closeErr
}

func (s *Stream) close(ctx context.Context) error {
	s.mu.Lock()
	s.closed = true
	s.sealLocked()
	s.mu.Unlock()
	close(s.closing)

	select {
	case <-s.workerDone:
	case <-ctx.Done():
		s.stop()
		<-s.workerDone
	}
	s.stop()
	<-s.spillerDone

	s.mu.Lock()
	var batches []memBatch
	for len(s.queue) > 0 {
		batches = append(batches, s.popLocked())
	}
	left := s.leftover
	s.leftover = nil
	s.mu.Unlock()

	var lost, spooled int64
	keep := func(src Source, lines []Line, body []byte) {
		if s.spool != nil {
			evicted, err := s.spool.write(s.cfg.LogStoreID, src, lines, body)
			s.dropSpool.Add(evicted)
			if err == nil {
				spooled++
				return
			}
			s.diag.always("could not spool %d lines on shutdown: %v", len(lines), err)
			if errors.Is(err, errSpoolFull) {
				s.dropSpool.Add(int64(len(lines)))
				return
			}
		}
		lost += int64(len(lines))
	}
	// A job read from a spool file is still on disk; only memory needs
	// keeping.
	if left != nil && left.file == "" {
		for _, p := range left.parts {
			keep(left.source, p.lines, p.body)
		}
	}
	for _, b := range batches {
		keep(s.source, b.lines, nil)
	}
	if spooled > 0 {
		s.diag.always("spooled %d batches on shutdown; the next start resends them", spooled)
	}
	if lost > 0 {
		s.dropClosed.Add(lost)
		s.diag.always("dropped %d lines on shutdown: not delivered in time and no spool to keep them", lost)
		return fmt.Errorf("logintake: %d lines dropped on close", lost)
	}
	return nil
}
