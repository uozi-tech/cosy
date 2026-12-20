package logger

import (
	"log"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/uozi-tech/cosy/settings"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
)

var (
	logger atomic.Pointer[zap.SugaredLogger]
	// localLogger writes to the console and the log files only.
	localLogger     atomic.Pointer[zap.SugaredLogger]
	loggerLifecycle sync.Mutex
)

// init initializes a basic debug-level logger to prevent nil pointer issues
func init() {
	// First, define our level-handling logic.
	highPriority := zap.LevelEnablerFunc(func(lvl zapcore.Level) bool {
		return lvl >= zapcore.ErrorLevel
	})
	lowPriority := zap.LevelEnablerFunc(func(lvl zapcore.Level) bool {
		return lvl < zapcore.ErrorLevel
	})

	// Directly output to stdout and stderr, and add caller information.
	consoleDebugging := zapcore.Lock(os.Stdout)
	consoleErrors := zapcore.Lock(os.Stderr)
	encodeCaller := zapcore.FullCallerEncoder
	encoderConfig := zapcore.EncoderConfig{
		// Keys can be anything except the empty string.
		TimeKey:        "T",
		LevelKey:       "L",
		NameKey:        "N",
		CallerKey:      "C",
		FunctionKey:    zapcore.OmitKey,
		MessageKey:     "M",
		StacktraceKey:  "S",
		LineEnding:     zapcore.DefaultLineEnding,
		EncodeLevel:    zapcore.CapitalLevelEncoder,
		EncodeTime:     zapcore.ISO8601TimeEncoder,
		EncodeDuration: zapcore.StringDurationEncoder,
		EncodeCaller:   encodeCaller,
	}

	encoderConfig.EncodeTime = zapcore.TimeEncoderOfLayout(time.DateTime)
	encoderConfig.ConsoleSeparator = "\t"
	encoderConfig.EncodeLevel = colorLevelEncoder
	consoleEncoder := zapcore.NewConsoleEncoder(encoderConfig)

	cores := []zapcore.Core{
		zapcore.NewCore(consoleEncoder, consoleErrors, highPriority),
		zapcore.NewCore(consoleEncoder, consoleDebugging, lowPriority),
	}

	core := zapcore.NewTee(cores...)
	localLogger.Store(zap.New(core, zap.AddCaller()).WithOptions(zap.AddCallerSkip(1)).Sugar())
	logger.Store(localLogger.Load())
}

// Init initializes the logger with the given mode and overrides the basic logger configuration.
func Init(mode string) {
	loggerLifecycle.Lock()
	defer loggerLifecycle.Unlock()

	closeDefaultSLSWriter()
	stopLogIntakeLocked(false)

	// First, define our level-handling logic.
	highPriority := zap.LevelEnablerFunc(func(lvl zapcore.Level) bool {
		return lvl >= zapcore.ErrorLevel
	})
	lowPriority := zap.LevelEnablerFunc(func(lvl zapcore.Level) bool {
		switch mode {
		case gin.ReleaseMode:
			return lvl >= zapcore.InfoLevel && lvl < zapcore.ErrorLevel
		default:
			fallthrough
		case gin.DebugMode:
			return lvl < zapcore.ErrorLevel
		}
	})

	// Directly output to stdout and stderr, and add caller information.
	consoleDebugging := zapcore.Lock(os.Stdout)
	consoleErrors := zapcore.Lock(os.Stderr)
	encodeCaller := zapcore.FullCallerEncoder
	if mode == gin.ReleaseMode {
		encodeCaller = zapcore.ShortCallerEncoder
	}
	encoderConfig := zapcore.EncoderConfig{
		// Keys can be anything except the empty string.
		TimeKey:        "T",
		LevelKey:       "L",
		NameKey:        "N",
		CallerKey:      "C",
		FunctionKey:    zapcore.OmitKey,
		MessageKey:     "M",
		StacktraceKey:  "S",
		LineEnding:     zapcore.DefaultLineEnding,
		EncodeLevel:    zapcore.CapitalLevelEncoder,
		EncodeTime:     zapcore.ISO8601TimeEncoder,
		EncodeDuration: zapcore.StringDurationEncoder,
		EncodeCaller:   encodeCaller,
	}
	encoderConfig.EncodeTime = zapcore.TimeEncoderOfLayout(time.DateTime + ".000")
	encoderConfig.ConsoleSeparator = "\t"
	encoderConfig.EncodeLevel = colorLevelEncoder
	consoleEncoder := zapcore.NewConsoleEncoder(encoderConfig)

	cores := []zapcore.Core{
		zapcore.NewCore(consoleEncoder, consoleErrors, highPriority),
		zapcore.NewCore(consoleEncoder, consoleDebugging, lowPriority),
	}

	if settings.LogSettings.EnableFileLog {
		fileCores, err := NewFileCores(mode, highPriority, lowPriority)
		if err != nil {
			log.Fatalf("init file logger: %v", err)
		}
		cores = append(cores, fileCores...)
	}

	// Initialize enhanced logger (console + file only)
	core := zapcore.NewTee(cores...)
	localLogger.Store(zap.New(core, zap.AddCaller()).WithOptions(zap.AddCallerSkip(1)).Sugar())
	logger.Store(localLogger.Load())

	// Now add SLS support if enabled
	if settings.SLSSettings.Enable() {
		addSLSSupport(mode, highPriority, lowPriority)
	}

	destinationCoreInstalled = false
	loggerMode = mode
	loggerLevels = zap.LevelEnablerFunc(func(lvl zapcore.Level) bool {
		return highPriority(lvl) || lowPriority(lvl)
	})
	startLogIntakeLocked()
	if hasRuntimeDestinations() {
		installDestinationCoreLocked()
	}
}

// AddSLSSupport adds SLS logging support to the existing logger
func AddSLSSupport(mode string, highPriority, lowPriority zap.LevelEnablerFunc) {
	loggerLifecycle.Lock()
	defer loggerLifecycle.Unlock()
	addSLSSupport(mode, highPriority, lowPriority)
}

func addSLSSupport(mode string, highPriority, lowPriority zap.LevelEnablerFunc) {
	// Initialize SLS writer for default logging
	slsWriter := NewSLSWriter(settings.SLSSettings.DefaultLogStoreName)
	if err := slsWriter.InitProducer(); err != nil {
		log.Printf("Failed to initialize SLS producer for default logging: %v", err)
		return
	}

	slsEncoder := GetSLSEncoder(mode)

	// Get current cores from existing logger
	currentCore := GetLogger().Desugar().Core()

	// Create new SLS cores
	slsCores := []zapcore.Core{
		zapcore.NewCore(slsEncoder, zapcore.AddSync(slsWriter), highPriority),
		zapcore.NewCore(slsEncoder, zapcore.AddSync(slsWriter), lowPriority),
	}

	// Combine existing cores with SLS cores
	newCore := zapcore.NewTee(append([]zapcore.Core{currentCore}, slsCores...)...)

	// Replace the logger with one that includes SLS support
	logger.Store(zap.New(newCore, zap.AddCaller()).WithOptions(zap.AddCallerSkip(1)).Sugar())
	replaceDefaultSLSWriter(slsWriter)
}

// Sync flushes any buffered log entries. It also closes the SLS producers and
// every log destination, the direct writer's included, after sending what they
// hold within FlushTimeoutSeconds of [sls] and [log_intake]. Call it once the
// server has drained, as the last thing before the process exits.
func Sync() {
	loggerLifecycle.Lock()
	defer loggerLifecycle.Unlock()
	// Audit records of the last requests are still being built after the
	// server has drained; give them part of the flush budget to reach SLS and
	// the destinations before those close.
	if hasAuditDestinations() {
		waitForAudits(flushTimeout() / 2)
	} else if GetAuditProducer() != nil {
		waitForAudits(settings.SLSSettings.FlushTimeout() / 2)
	}
	_ = GetLogger().Sync()
	var closing sync.WaitGroup
	closing.Go(closeDefaultSLSWriter)
	closing.Go(func() { closeSLSProducer(auditProducer.Swap(nil)) })
	closing.Go(func() { stopLogIntakeLocked(true) })
	closing.Wait()
}

// GetLogger returns the logger.
func GetLogger() *zap.SugaredLogger {
	return logger.Load()
}

// "Debug" logs a message at DebugLevel.
func Debug(args ...any) {
	GetLogger().Debugln(args...)
}

// Info logs a message at InfoLevel.
func Info(args ...any) {
	GetLogger().Infoln(args...)
}

// Warn logs a message at WarnLevel.
func Warn(args ...any) {
	GetLogger().Warnln(args...)
}

// Error logs a message at ErrorLevel.
func Error(args ...any) {
	GetLogger().Errorln(args...)
}

// DPanic logs a message at DPanicLevel.
func DPanic(args ...any) {
	GetLogger().DPanic(args...)
}

// Panic logs a message at PanicLevel.
func Panic(args ...any) {
	GetLogger().Panicln(args...)
}

// Fatal logs a message at FatalLevel.
func Fatal(args ...any) {
	GetLogger().Fatalln(args...)
}

// Debugf logs a message at DebugLevel.
func Debugf(format string, args ...any) {
	GetLogger().Debugf(format, args...)
}

// Infof logs a message at InfoLevel.
func Infof(format string, args ...any) {
	GetLogger().Infof(format, args...)
}

// Warnf logs a message at WarnLevel.
func Warnf(format string, args ...any) {
	GetLogger().Warnf(format, args...)
}

// Errorf logs a message at ErrorLevel.
func Errorf(format string, args ...any) {
	GetLogger().Errorf(format, args...)
}

// DPanicf logs a message at DPanicLevel.
func DPanicf(format string, args ...any) {
	GetLogger().DPanicf(format, args...)
}

// Panicf logs a message at PanicLevel.
func Panicf(format string, args ...any) {
	GetLogger().Panicf(format, args...)
}

// Fatalf logs a message at FatalLevel.
func Fatalf(format string, args ...any) {
	GetLogger().Fatalf(format, args...)
}
