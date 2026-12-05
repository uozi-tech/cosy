package logger

import (
	"fmt"
	"io"
	"os"
	"time"

	"github.com/uozi-tech/cosy/logintake"
	"github.com/uozi-tech/cosy/settings"
)

// Tags and topics the SLS producers attach, repeated on the direct streams
// so filters written against SLS-fed rows keep matching.
const (
	runtimeTagType = "System"
	auditTagType   = Topic
)

var (
	// Guarded by destinationsMu.
	builtinRuntime *logintake.Stream
	builtinAudit   *logintake.Stream
	// logIntakeStreams is what LogIntakeStats reports: the running streams,
	// or after Sync the ones it closed.
	logIntakeStreams map[string]*logintake.Stream

	// logIntakeDiagnostics is where the direct streams complain; nil means
	// stderr. Never a cosy logger, which would feed the stream itself.
	logIntakeDiagnostics io.Writer
)

// startLogIntakeLocked starts the direct streams [log_intake] asks for. A
// stream that cannot start is reported on stderr and left out; logging
// carries on without it. Callers hold loggerLifecycle.
func startLogIntakeLocked() {
	s := settings.LogIntakeSettings
	if !s.Enable() {
		destinationsMu.Lock()
		logIntakeStreams = nil
		destinationsMu.Unlock()
		return
	}
	base := logintake.Config{
		URL:           s.URL,
		Token:         s.Token,
		Host:          s.GetSource(),
		Service:       s.Service,
		Version:       s.Version,
		Instance:      logintake.NewInstance(),
		SpoolDir:      s.SpoolDir,
		MaxQueueBytes: s.QueueLimit(),
		MaxSpoolBytes: s.SpoolLimit(),
		Diagnostics:   logIntakeDiagnostics,
	}
	start := func(storeID, topic, tagType string) *logintake.Stream {
		if storeID == "" {
			return nil
		}
		cfg := base
		cfg.LogStoreID = storeID
		cfg.Topic = topic
		cfg.Tags = [][2]string{{"type", tagType}}
		stream, err := logintake.New(cfg)
		if err != nil {
			_, _ = fmt.Fprintf(diagnosticsWriter(), "cosy logger: log intake for store %s not started: %v\n", storeID, err)
			return nil
		}
		return stream
	}
	runtime := start(s.DefaultLogStoreID, "", runtimeTagType)
	audit := start(s.APILogStoreID, Topic, auditTagType)

	destinationsMu.Lock()
	builtinRuntime, builtinAudit = runtime, audit
	logIntakeStreams = map[string]*logintake.Stream{}
	if runtime != nil {
		logIntakeStreams["default"] = runtime
	}
	if audit != nil {
		logIntakeStreams["api"] = audit
	}
	rebuildDestinationsLocked()
	destinationsMu.Unlock()
}

func diagnosticsWriter() io.Writer {
	if logIntakeDiagnostics != nil {
		return logIntakeDiagnostics
	}
	return os.Stderr
}

// stopLogIntakeLocked detaches the built-in streams and closes them within
// the flush budget. With all set, registered destinations go too (Sync);
// otherwise they stay (a repeated Init). Callers hold loggerLifecycle.
func stopLogIntakeLocked(all bool) {
	destinationsMu.Lock()
	var list []Destination
	if builtinRuntime != nil {
		list = append(list, builtinRuntime)
	}
	if builtinAudit != nil {
		list = append(list, builtinAudit)
	}
	builtinRuntime, builtinAudit = nil, nil
	if all {
		for _, r := range registered {
			list = append(list, r.d)
		}
		registered = nil
	}
	rebuildDestinationsLocked()
	destinationsMu.Unlock()
	closeDestinations(flushTimeout(), list)
}

func flushTimeout() time.Duration {
	return settings.LogIntakeSettings.FlushTimeout()
}

// LogIntakeStats returns the counters of the direct writer's streams, keyed
// "api" and "default". After Sync, until the next Init, it returns the final
// counters of the streams Sync closed, so a process can report them on its
// way out.
func LogIntakeStats() map[string]logintake.Stats {
	destinationsMu.Lock()
	defer destinationsMu.Unlock()
	out := make(map[string]logintake.Stats, len(logIntakeStreams))
	for k, s := range logIntakeStreams {
		out[k] = s.Stats()
	}
	return out
}
