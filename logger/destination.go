package logger

import (
	"context"
	"fmt"
	"os"
	"slices"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
)

// Kind selects which log a Destination receives.
type Kind int

const (
	// KindRuntime is the run log: every entry of the default logger, with
	// exactly the fields the SLS writer sends.
	KindRuntime Kind = iota
	// KindAudit is the API audit record AuditMiddleware builds.
	KindAudit
)

// Destination is a place log records leave the process for, next to or
// instead of SLS. The direct writer (logintake.Stream) is one.
//
// Send is called from inside the logger: it must return without blocking
// and must not log through this package, or it would feed itself. Fields
// are sorted by key and belong to the destination after the call.
type Destination interface {
	Send(t time.Time, fields [][2]string)
	Close(ctx context.Context) error
}

type registration struct {
	kind Kind
	d    Destination
}

type destinationSet struct {
	runtime []Destination
	audit   []Destination
}

var (
	// destinationsMu guards registered and the built-in streams; dispatch
	// reads only the immutable snapshot in activeDestinations.
	destinationsMu     sync.Mutex
	registered         []*registration
	activeDestinations atomic.Pointer[destinationSet]

	// Guarded by loggerLifecycle.
	destinationCoreInstalled bool
	loggerMode               string
	loggerLevels             zapcore.LevelEnabler = zapcore.DebugLevel
)

// RegisterDestination adds a destination for one kind of log. It stays
// across a repeated Init; Sync closes and removes it with the built-in
// ones. The returned function removes it without closing it.
//
// A runtime destination counts as a remote run log: from then on session
// logs are no longer also kept in the request's memory buffer, the same as
// with SLS.
func RegisterDestination(kind Kind, d Destination) (unregister func()) {
	loggerLifecycle.Lock()
	defer loggerLifecycle.Unlock()
	r := &registration{kind: kind, d: d}
	destinationsMu.Lock()
	registered = append(registered, r)
	rebuildDestinationsLocked()
	destinationsMu.Unlock()
	if kind == KindRuntime {
		installDestinationCoreLocked()
	}
	return func() {
		destinationsMu.Lock()
		defer destinationsMu.Unlock()
		registered = slices.DeleteFunc(registered, func(x *registration) bool { return x == r })
		rebuildDestinationsLocked()
	}
}

func rebuildDestinationsLocked() {
	set := &destinationSet{}
	if builtinRuntime != nil {
		set.runtime = append(set.runtime, builtinRuntime)
	}
	if builtinAudit != nil {
		set.audit = append(set.audit, builtinAudit)
	}
	for _, r := range registered {
		switch r.kind {
		case KindRuntime:
			set.runtime = append(set.runtime, r.d)
		case KindAudit:
			set.audit = append(set.audit, r.d)
		}
	}
	activeDestinations.Store(set)
}

func hasRuntimeDestinations() bool {
	set := activeDestinations.Load()
	return set != nil && len(set.runtime) > 0
}

func hasAuditDestinations() bool {
	set := activeDestinations.Load()
	return set != nil && len(set.audit) > 0
}

// HasRemoteRuntimeLogs reports whether run-log entries leave the process,
// through SLS or a runtime destination. Session logs are then found by
// correlation ID in that log instead of being buffered for the audit record.
func HasRemoteRuntimeLogs() bool {
	return HasSLSSupport() || hasRuntimeDestinations()
}

func sendToDestinations(kind Kind, t time.Time, fields [][2]string) {
	set := activeDestinations.Load()
	if set == nil {
		return
	}
	list := set.runtime
	if kind == KindAudit {
		list = set.audit
	}
	for i, d := range list {
		f := fields
		if i < len(list)-1 {
			f = slices.Clone(fields)
		}
		sendSafely(d, t, f)
	}
}

// sendSafely keeps a faulty destination from breaking the log call; its
// complaint goes to stderr because the logger is the caller.
func sendSafely(d Destination, t time.Time, fields [][2]string) {
	defer func() {
		if r := recover(); r != nil {
			_, _ = fmt.Fprintf(os.Stderr, "cosy logger: log destination %T panicked: %v\n", d, r)
		}
	}()
	d.Send(t, fields)
}

func mapFields(m map[string]string) [][2]string {
	fields := make([][2]string, 0, len(m))
	for k, v := range m {
		fields = append(fields, [2]string{k, v})
	}
	sort.Slice(fields, func(i, j int) bool { return fields[i][0] < fields[j][0] })
	return fields
}

// destinationWriter feeds the runtime destinations from a zap core that
// encodes with the SLS encoder, so a line has the same fields on both paths.
type destinationWriter struct{}

func (destinationWriter) Write(p []byte) (int, error) {
	fields, err := jsonLineFields(p)
	if err != nil {
		return len(p), err
	}
	sendToDestinations(KindRuntime, time.Now(), fields)
	return len(p), nil
}

func (destinationWriter) Sync() error { return nil }

// installDestinationCoreLocked adds the runtime destination core to the
// current logger once per Init. Its level check also asks whether any
// runtime destination is registered, so after Sync removes them nothing is
// encoded for them.
func installDestinationCoreLocked() {
	if destinationCoreInstalled {
		return
	}
	levels := loggerLevels
	enabler := zap.LevelEnablerFunc(func(l zapcore.Level) bool {
		return levels.Enabled(l) && hasRuntimeDestinations()
	})
	core := zapcore.NewCore(GetSLSEncoder(loggerMode), destinationWriter{}, enabler)
	newCore := zapcore.NewTee(GetLogger().Desugar().Core(), core)
	logger.Store(zap.New(newCore, zap.AddCaller()).WithOptions(zap.AddCallerSkip(1)).Sugar())
	destinationCoreInstalled = true
}

// closeDestinationsLocked closes the given destinations in parallel under
// one deadline.
func closeDestinations(timeout time.Duration, list []Destination) {
	if len(list) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	var wg sync.WaitGroup
	for _, d := range list {
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() {
				if r := recover(); r != nil {
					_, _ = fmt.Fprintf(os.Stderr, "cosy logger: closing log destination %T panicked: %v\n", d, r)
				}
			}()
			_ = d.Close(ctx)
		}()
	}
	wg.Wait()
}
