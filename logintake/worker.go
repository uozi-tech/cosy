package logintake

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// part is one request body. body is kept once encoded so every retry sends
// the same bytes; lines are kept to split the part on 413.
type part struct {
	lines []Line
	body  []byte
}

// job is a unit the worker finishes before taking the next: a memory batch,
// or a spool file and the parts it was split into. A spooled job carries the
// source it was written with, which may be an earlier instance's.
type job struct {
	source Source
	file   string
	parts  []part
	// splits counts the times a part was halved because of a 400.
	splits int
}

type outcome int

const (
	outcomeOK outcome = iota
	outcomeInvalid
	outcomeTooLarge
	outcomeAuth
	outcomeRetry
	outcomeStopped
)

type result struct {
	outcome    outcome
	status     int
	code       string
	message    string
	retryAfter time.Duration
}

const (
	maxRetryAfter = 5 * time.Minute
	// maxInvalidSplits bounds the requests spent on finding the bad lines of a
	// batch: each takes about ten splits. A batch refused for what all its
	// lines share would otherwise be sent line by line.
	maxInvalidSplits = 40
)

func encodeBatch(storeID string, src Source, lines []Line) (body []byte, raw int, err error) {
	data, err := json.Marshal(Batch{LogStoreID: storeID, Source: src, Lines: lines})
	if err != nil {
		return nil, 0, err
	}
	var buf bytes.Buffer
	zw, _ := gzip.NewWriterLevel(&buf, gzip.BestSpeed)
	if _, err := zw.Write(data); err != nil {
		return nil, 0, err
	}
	if err := zw.Close(); err != nil {
		return nil, 0, err
	}
	return buf.Bytes(), len(data), nil
}

func splitPart(p part) (part, part) {
	half := len(p.lines) / 2
	return part{lines: p.lines[:half:half]}, part{lines: p.lines[half:]}
}

func (s *Stream) run() {
	defer close(s.workerDone)
	for panics := 0; !s.work(); panics++ {
		// A fault that comes straight back must not spin.
		if !s.sleep(s.backoff(panics)) {
			return
		}
	}
}

// work sends until the stream ends. It returns false after a panic, which
// costs the job it happened on: sent again, it might panic forever.
func (s *Stream) work() (done bool) {
	var j *job
	defer func() {
		if r := recover(); r != nil {
			s.diag.always("sender panicked and starts again: %v", r)
			s.abandon(j)
		}
	}()
	for {
		j = nil
		if j = s.next(); j == nil {
			return true
		}
		if !s.deliver(j) {
			s.mu.Lock()
			s.leftover = j
			s.mu.Unlock()
			return true
		}
	}
}

// abandon gives up what is left of j. A spool file is kept for inspection.
func (s *Stream) abandon(j *job) {
	switch {
	case j == nil:
	case j.file != "":
		s.spool.quarantine(spoolFile{name: j.file}, errors.New("the sender panicked on it"))
	default:
		for _, p := range j.parts {
			s.noteDropped(&s.dropInvalid, int64(len(p.lines)))
		}
	}
}

// next returns the next job, waiting for one. Spooled files go first so
// order is kept after a spill; once closing, memory goes first because the
// files survive the exit anyway. nil means stop.
func (s *Stream) next() *job {
	for {
		if s.stopCtx.Err() != nil {
			return nil
		}
		closing := isDone(s.closing)
		if !closing && s.spool != nil {
			if j := s.spool.next(s.cfg.LogStoreID); j != nil {
				return j
			}
		}
		s.mu.Lock()
		if len(s.queue) == 0 && len(s.pending) > 0 &&
			(closing || time.Since(s.pendingSince) >= s.cfg.MaxBatchDelay) {
			s.sealLocked()
		}
		if len(s.queue) > 0 {
			b := s.popLocked()
			s.mu.Unlock()
			return &job{source: s.source, parts: []part{{lines: b.lines}}}
		}
		var wait time.Duration
		if len(s.pending) > 0 {
			wait = s.cfg.MaxBatchDelay - time.Since(s.pendingSince)
		}
		s.mu.Unlock()
		if closing {
			return nil
		}

		if !s.waitForWork(wait) {
			return nil
		}
	}
}

// waitForWork waits for a new line, the batch delay, close or stop; false
// means stop.
func (s *Stream) waitForWork(wait time.Duration) bool {
	var timer <-chan time.Time
	if wait > 0 {
		t := time.NewTimer(wait)
		defer t.Stop()
		timer = t.C
	}
	select {
	case <-s.wake:
	case <-timer:
	case <-s.closing:
	case <-s.stopCtx.Done():
		return false
	}
	return true
}

func isDone(ch chan struct{}) bool {
	select {
	case <-ch:
		return true
	default:
		return false
	}
}

// deliver sends every part of j. It returns false when the stream was
// stopped with parts left, which stay in j.
func (s *Stream) deliver(j *job) bool {
	attempt := 0
	for len(j.parts) > 0 {
		p := &j.parts[0]
		if p.body == nil {
			body, raw, err := encodeBatch(s.cfg.LogStoreID, j.source, p.lines)
			switch {
			case err != nil:
				s.diag.limited("encode", "dropped %d lines that could not be encoded: %v", len(p.lines), err)
				s.noteDropped(&s.dropInvalid, int64(len(p.lines)))
				j.parts = j.parts[1:]
				continue
			case len(body) > wireLimit || raw > rawLimit:
				if len(p.lines) > 1 {
					a, b := splitPart(*p)
					j.parts = append([]part{a, b}, j.parts[1:]...)
					continue
				}
				s.diag.limited("too_large", "dropped a line of %d bytes encoded, over the intake limit", raw)
				s.noteDropped(&s.dropTooLarge, 1)
				j.parts = j.parts[1:]
				continue
			}
			p.body = body
		}

		r := s.post(p.body)
		switch r.outcome {
		case outcomeOK:
			s.sentLines.Add(int64(len(p.lines)))
			s.sentBatches.Add(1)
			j.parts = j.parts[1:]
			attempt = 0
			s.queueNotice()
		case outcomeInvalid:
			// One bad line is enough for the receiver to refuse a batch.
			if len(p.lines) > 1 && j.splits < maxInvalidSplits {
				j.splits++
				a, b := splitPart(*p)
				j.parts = append([]part{a, b}, j.parts[1:]...)
				continue
			}
			s.diag.limited("invalid", "dropped a batch of %d lines the intake refused (%d %s): %s", len(p.lines), r.status, r.code, r.message)
			s.noteDropped(&s.dropInvalid, int64(len(p.lines)))
			j.parts = j.parts[1:]
		case outcomeTooLarge:
			if len(p.lines) > 1 {
				a, b := splitPart(*p)
				j.parts = append([]part{a, b}, j.parts[1:]...)
				continue
			}
			s.diag.limited("too_large", "dropped a single line the intake refused as too large (%d %s)", r.status, r.code)
			s.noteDropped(&s.dropTooLarge, int64(len(p.lines)))
			j.parts = j.parts[1:]
		case outcomeAuth:
			s.retries.Add(1)
			s.diag.limited("auth", "intake refused the batch (%d %s: %s); keeping it and retrying every %s until the configuration is fixed", r.status, r.code, r.message, s.cfg.AuthRetry)
			if !s.sleep(jitter(s.cfg.AuthRetry)) {
				return false
			}
		case outcomeRetry:
			s.retries.Add(1)
			d := s.backoff(attempt)
			attempt++
			if r.retryAfter > d {
				d = r.retryAfter
			}
			s.diag.limited("retry", "intake unavailable (%s), retrying in %s", r.describe(), d.Round(time.Millisecond))
			if !s.sleep(d) {
				return false
			}
		case outcomeStopped:
			return false
		}
	}
	if j.file != "" {
		s.spool.remove(j.file)
	}
	return true
}

func (r result) describe() string {
	if r.status == 0 {
		return r.message
	}
	if r.code == "" {
		return strconv.Itoa(r.status)
	}
	return fmt.Sprintf("%d %s", r.status, r.code)
}

// backoff is exponential with jitter so many processes restarting together
// do not retry in step.
func (s *Stream) backoff(attempt int) time.Duration {
	d := s.cfg.RetryBase
	for i := 0; i < attempt && d < s.cfg.RetryMax; i++ {
		d *= 2
	}
	return jitter(min(d, s.cfg.RetryMax))
}

// jitter returns a duration in [d/2, d].
func jitter(d time.Duration) time.Duration {
	if d <= 1 {
		return d
	}
	half := d / 2
	return half + rand.N(d-half+1)
}

// sleep waits d. The first close interrupts it once, so a shutdown retries
// at once instead of spending its flush budget in a backoff; the hard stop
// ends it for good.
func (s *Stream) sleep(d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	var closing chan struct{}
	if !s.sawClosing {
		closing = s.closing
	}
	select {
	case <-t.C:
		return true
	case <-closing:
		s.sawClosing = true
		return true
	case <-s.stopCtx.Done():
		return false
	}
}

func (s *Stream) post(body []byte) result {
	ctx, cancel := context.WithTimeout(s.stopCtx, s.cfg.RequestTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.endpoint, bytes.NewReader(body))
	if err != nil {
		return result{outcome: outcomeRetry, message: err.Error()}
	}
	req.Header.Set("Authorization", "Bearer "+s.cfg.Token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Content-Encoding", "gzip")
	req.Header.Set("User-Agent", "cosy-logintake")
	resp, err := s.client.Do(req)
	if err != nil {
		if s.stopCtx.Err() != nil {
			return result{outcome: outcomeStopped}
		}
		return result{outcome: outcomeRetry, message: networkError(err)}
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))

	r := result{status: resp.StatusCode}
	var eb ErrorBody
	if json.Unmarshal(data, &eb) == nil {
		r.code, r.message = eb.Code, truncate(eb.Message, 300)
	}
	switch code := resp.StatusCode; {
	case code >= 200 && code < 300:
		r.outcome = outcomeOK
	case code == http.StatusBadRequest:
		r.outcome = outcomeInvalid
	case code == http.StatusRequestEntityTooLarge:
		r.outcome = outcomeTooLarge
	case code == http.StatusRequestTimeout || code == http.StatusTooManyRequests || code >= 500:
		r.outcome = outcomeRetry
		r.retryAfter = parseRetryAfter(resp.Header.Get("Retry-After"))
	default:
		// 401, 403 and anything else a proxy or a wrong URL produces (404,
		// 3xx): retrying fast will not help, dropping would lose audit
		// records over a fixable configuration.
		r.outcome = outcomeAuth
	}
	return r
}

// networkError describes a transport failure without the request URL's
// query or anything from the request headers.
func networkError(err error) string {
	var ue interface{ Unwrap() error }
	if errors.As(err, &ue) && ue.Unwrap() != nil {
		return truncate(ue.Unwrap().Error(), 300)
	}
	return truncate(err.Error(), 300)
}

func parseRetryAfter(v string) time.Duration {
	v = strings.TrimSpace(v)
	if v == "" {
		return 0
	}
	var d time.Duration
	if secs, err := strconv.Atoi(v); err == nil && secs > 0 {
		d = time.Duration(secs) * time.Second
	} else if t, err := http.ParseTime(v); err == nil {
		d = time.Until(t)
	}
	return max(0, min(d, maxRetryAfter))
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}

func (s *Stream) spiller() {
	defer close(s.spillerDone)
	if s.spool == nil {
		return
	}
	for !s.spill() {
		// The batch it panicked on is gone; go on with the others.
		notify(s.spillWake)
	}
}

// spill moves batches over the memory limit to disk until the stream stops. It
// returns false after a panic.
func (s *Stream) spill() (done bool) {
	var b memBatch
	defer func() {
		if r := recover(); r != nil {
			s.diag.always("spooling panicked and starts again, dropped %d lines: %v", len(b.lines), r)
			s.noteDropped(&s.dropSpool, int64(len(b.lines)))
		}
	}()
	for {
		select {
		case <-s.spillWake:
		case <-s.stopCtx.Done():
			return true
		}
		for {
			s.mu.Lock()
			if s.pendingBytes+s.queueBytes <= s.cfg.MaxQueueBytes || len(s.queue) == 0 {
				s.mu.Unlock()
				break
			}
			b = s.popLocked()
			s.mu.Unlock()
			evicted, err := s.spool.write(s.cfg.LogStoreID, s.source, b.lines, nil)
			s.noteDropped(&s.dropSpool, evicted)
			if err != nil {
				s.diag.limited("spill", "could not spool %d lines, dropped: %v", len(b.lines), err)
				s.noteDropped(&s.dropSpool, int64(len(b.lines)))
			}
			b = memBatch{}
		}
	}
}
