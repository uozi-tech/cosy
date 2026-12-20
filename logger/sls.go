package logger

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/uozi-tech/cosy/settings"
	"github.com/uozi-tech/cosy/sls"
	"go.uber.org/zap/zapcore"
)

const Topic = "audit"

// Audit producer instance for API audit logging
var auditProducer atomic.Pointer[sls.Producer]

var (
	defaultSLSWriterMu sync.Mutex
	defaultSLSWriter   *SLSWriter
	slsSupportActive   atomic.Bool
)

// HasSLSSupport reports whether the default logger has an initialized SLS
// producer. Configuration alone is not enough: failed initialization keeps the
// bounded in-memory fallback enabled.
func HasSLSSupport() bool {
	return slsSupportActive.Load()
}

// SLSWriter is a writer that sends logs to SLS
type SLSWriter struct {
	logStore string
	producer *sls.Producer
}

// NewSLSWriter creates a new SLS writer
func NewSLSWriter(logStore string) *SLSWriter {
	return &SLSWriter{
		logStore: logStore,
	}
}

// Write implements io.Writer interface
func (w *SLSWriter) Write(p []byte) (n int, err error) {
	if w.producer == nil {
		return len(p), fmt.Errorf("SLS producer not initialized")
	}

	fields, err := jsonLineFields(p)
	if err != nil {
		return len(p), err
	}

	now := time.Now()
	l := &sls.Log{
		Time:   uint32(now.Unix()),
		TimeNs: uint32(now.Nanosecond()),
	}
	for _, f := range fields {
		l.Contents = append(l.Contents, &sls.LogContent{
			Key:   f[0],
			Value: f[1],
		})
	}

	err = slsSendLog(w.producer,
		settings.SLSSettings.ProjectName,
		w.logStore,
		"",
		settings.SLSSettings.GetSource(),
		l,
	)
	if errors.Is(err, sls.ErrQueueFull) || errors.Is(err, sls.ErrProducerClosed) {
		// zap would print a line for each. The producer reports a full queue
		// itself, and after Sync the console still has the entry.
		return len(p), nil
	}

	return len(p), err
}

// jsonLineFields splits one JSON log line into key/value strings sorted by
// key, each value formatted with %v. The SLS writer and the runtime
// destinations both use it so one entry reads the same in either store,
// numbers in %v's float formatting included.
func jsonLineFields(p []byte) ([][2]string, error) {
	var entry map[string]any
	if err := json.Unmarshal(p, &entry); err != nil {
		return nil, err
	}
	fields := make([][2]string, 0, len(entry))
	for key, value := range entry {
		fields = append(fields, [2]string{key, fmt.Sprintf("%v", value)})
	}
	sort.Slice(fields, func(i, j int) bool { return fields[i][0] < fields[j][0] })
	return fields, nil
}

// slsSendLog is where every SLS record leaves the logger; tests replace it
// to see what SLS would have received.
var slsSendLog = func(p *sls.Producer, project, logstore, topic, source string, l *sls.Log) error {
	return p.SendLog(project, logstore, topic, source, l)
}

// newSLSProducerFunc builds the SLS producers; tests replace it to avoid
// the SLS network calls made while initializing.
var newSLSProducerFunc = newSLSProducer

// GetSLSEncoder returns a JSON encoder for SLS
func GetSLSEncoder(mode string) zapcore.Encoder {
	encoderCaller := zapcore.FullCallerEncoder
	if mode == gin.ReleaseMode {
		encoderCaller = zapcore.ShortCallerEncoder
	}

	encoderConfig := zapcore.EncoderConfig{
		TimeKey:        "time",
		LevelKey:       "level",
		NameKey:        "logger",
		CallerKey:      "caller",
		FunctionKey:    zapcore.OmitKey,
		MessageKey:     "msg",
		StacktraceKey:  "stacktrace",
		LineEnding:     zapcore.DefaultLineEnding,
		EncodeLevel:    zapcore.LowercaseLevelEncoder,
		EncodeTime:     zapcore.EpochTimeEncoder,
		EncodeDuration: zapcore.StringDurationEncoder,
		EncodeCaller:   encoderCaller,
	}

	return zapcore.NewJSONEncoder(encoderConfig)
}

func newSLSProducer(tagValue string) (*sls.Producer, error) {
	s := settings.SLSSettings
	if !s.Enable() {
		return nil, fmt.Errorf("SLS settings not enabled")
	}
	if err := InitializeSLS(); err != nil {
		return nil, fmt.Errorf("failed to initialize SLS LogStores and indexes: %w", err)
	}
	p, err := sls.NewProducer(sls.ProducerConfig{
		Endpoint:    s.EndPoint,
		Credentials: s.GetCredentials(),
		LogTags:     []*sls.LogTag{{Key: "type", Value: tagValue}},
		LogFunc:     slsLogFunc(),
	})
	if err != nil {
		return nil, fmt.Errorf("failed to create SLS producer: %w", err)
	}
	p.Start()
	return p, nil
}

// InitProducer initializes the SLS producer for this SLSWriter instance
func (w *SLSWriter) InitProducer() error {
	p, err := newSLSProducerFunc("System")
	if err != nil {
		return err
	}
	closeSLSProducer(w.producer)
	w.producer = p
	return nil
}

// closeSLSProducer sends what p holds, within the flush budget. The producer
// reports what it had to drop through slsLogFunc.
func closeSLSProducer(p *sls.Producer) {
	if p == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), settings.SLSSettings.FlushTimeout())
	defer cancel()
	_ = p.Close(ctx)
}

func replaceDefaultSLSWriter(writer *SLSWriter) {
	defaultSLSWriterMu.Lock()
	previous := defaultSLSWriter
	defaultSLSWriter = writer
	slsSupportActive.Store(writer != nil && writer.producer != nil)
	defaultSLSWriterMu.Unlock()
	if previous != nil {
		closeSLSProducer(previous.producer)
	}
}

func closeDefaultSLSWriter() {
	replaceDefaultSLSWriter(nil)
}

// InitAuditSLSProducer initializes the audit SLS producer for API audit
// logging. Sync closes it. The end of ctx does not: that is the moment the
// server starts to drain, and the requests it still serves are audited too.
func InitAuditSLSProducer(_ context.Context) error {
	p, err := newSLSProducerFunc(Topic)
	if err != nil {
		return err
	}
	closeSLSProducer(auditProducer.Swap(p))
	return nil
}

// GetAuditProducer returns the audit producer instance, nil after Sync.
func GetAuditProducer() *sls.Producer {
	return auditProducer.Load()
}

// slsLogFunc reports the producers' own problems on the console and in the log
// files only: in the run log they would go to SLS, through the producer that
// has the problem.
func slsLogFunc() sls.LogFunc {
	return func(level, msg string, keyvals ...any) {
		switch level {
		case "warn", "warning":
			localLogger.Load().Warnw(msg, keyvals...)
		case "error":
			localLogger.Load().Errorw(msg, keyvals...)
		}
	}
}
