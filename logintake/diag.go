package logintake

import (
	"fmt"
	"io"
	"strings"
	"sync"
	"time"
	"unicode"
)

// diagnostics writes the sender's own complaints. It must never be the cosy
// logger: a sender that logged through the core it feeds would queue its
// own errors and, while the intake is down, produce more of them each retry.
type diagnostics struct {
	mu       sync.Mutex
	w        io.Writer
	prefix   string
	interval time.Duration
	last     map[string]time.Time
	skipped  map[string]int
	now      func() time.Time
}

func newDiagnostics(w io.Writer, prefix string, interval time.Duration) *diagnostics {
	return &diagnostics{
		w:        w,
		prefix:   prefix,
		interval: interval,
		last:     make(map[string]time.Time),
		skipped:  make(map[string]int),
		now:      time.Now,
	}
}

// limited writes at most one message per key per interval and reports how
// many were held back in between.
func (d *diagnostics) limited(key, format string, args ...any) {
	d.mu.Lock()
	defer d.mu.Unlock()
	now := d.now()
	if last, ok := d.last[key]; ok && now.Sub(last) < d.interval {
		d.skipped[key]++
		return
	}
	d.last[key] = now
	msg := fmt.Sprintf(format, args...)
	if n := d.skipped[key]; n > 0 {
		msg += fmt.Sprintf(" (%d similar suppressed)", n)
		d.skipped[key] = 0
	}
	d.write(msg)
}

// always writes regardless of the limit; for the one-off shutdown summary.
func (d *diagnostics) always(format string, args ...any) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.write(fmt.Sprintf(format, args...))
}

func (d *diagnostics) write(msg string) {
	if d.w == nil {
		return
	}
	// A writer that panics must not take the sender down with it.
	defer func() { _ = recover() }()
	// Part of a message can come from the receiver or a proxy before it.
	msg = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, msg)
	_, _ = fmt.Fprintf(d.w, "%s %s%s\n", d.now().Format(time.RFC3339), d.prefix, msg)
}
