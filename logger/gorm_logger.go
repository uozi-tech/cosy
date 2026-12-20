package logger

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/uozi-tech/cosy/settings"
	"go.uber.org/zap/zapcore"
	gormlogger "gorm.io/gorm/logger"
)

// Request-scoped SQL logs are written to the default logger with correlation
// fields so they do not accumulate in memory until the request completes.
var (
	// Default Default logger
	DefaultGormLogger = NewGormLogger(log.New(os.Stdout, "\r\n", log.LstdFlags), gormlogger.Config{
		SlowThreshold:             200 * time.Millisecond,
		LogLevel:                  gormlogger.Warn,
		IgnoreRecordNotFoundError: false,
		Colorful:                  true,
	})
)

// Colors
const (
	Reset       = "\033[0m"
	Red         = "\033[31m"
	Green       = "\033[32m"
	Yellow      = "\033[33m"
	Blue        = "\033[34m"
	Magenta     = "\033[35m"
	Cyan        = "\033[36m"
	White       = "\033[37m"
	BlueBold    = "\033[34;1m"
	MagentaBold = "\033[35;1m"
	RedBold     = "\033[31;1m"
	YellowBold  = "\033[33;1m"
)

// GormLogger is a logger for gorm
type GormLogger struct {
	LogLevel gormlogger.LogLevel
	gormlogger.Writer
	gormlogger.Config
	infoStr, warnStr, errStr            string
	traceStr, traceErrStr, traceWarnStr string
}

// NewGormLogger creates a new GormLogger
func NewGormLogger(writer gormlogger.Writer, config gormlogger.Config) *GormLogger {
	var (
		infoStr      = "%s\n[info] "
		warnStr      = "%s\n[warn] "
		errStr       = "%s\n[error] "
		traceStr     = "%s\n[%.3fms] [rows:%v] %s"
		traceWarnStr = "%s %s\n[%.3fms] [rows:%v] %s"
		traceErrStr  = "%s %s\n[%.3fms] [rows:%v] %s"
	)

	if config.Colorful {
		infoStr = Green + "%s\n" + Reset + Green + "[info] " + Reset
		warnStr = BlueBold + "%s\n" + Reset + Magenta + "[warn] " + Reset
		errStr = Magenta + "%s\n" + Reset + Red + "[error] " + Reset
		traceStr = Green + "%s\n" + Reset + Yellow + "[%.3fms] " + BlueBold + "[rows:%v]" + Reset + " %s"
		traceWarnStr = Green + "%s " + Yellow + "%s\n" + Reset + RedBold + "[%.3fms] " + Yellow + "[rows:%v]" + Magenta + " %s" + Reset
		traceErrStr = RedBold + "%s " + MagentaBold + "%s\n" + Reset + Yellow + "[%.3fms] " + BlueBold + "[rows:%v]" + Reset + " %s"
	}

	return &GormLogger{
		LogLevel:     config.LogLevel,
		Writer:       writer,
		Config:       config,
		infoStr:      infoStr,
		warnStr:      warnStr,
		errStr:       errStr,
		traceStr:     traceStr,
		traceWarnStr: traceWarnStr,
		traceErrStr:  traceErrStr,
	}
}

// LogMode implements the gormlogger.Interface interface
func (l *GormLogger) LogMode(level gormlogger.LogLevel) gormlogger.Interface {
	newLogger := *l
	newLogger.LogLevel = level
	newLogger.Config.LogLevel = level
	return &newLogger
}

// Info implements the gormlogger.Interface interface
func (l *GormLogger) Info(ctx context.Context, msg string, data ...any) {
	if l.LogLevel >= gormlogger.Info {
		if sessionLogger := sessionLoggerFromContext(ctx); sessionLogger != nil {
			sessionLogger.logSQL(zapcore.InfoLevel, fmt.Sprintf(msg, data...), fileWithLineNum())
			return
		}
		l.Printf(l.infoStr+"%s", fileWithLineNum(), escapeControl(fmt.Sprintf(msg, data...)))
	}
}

// Warn implements the gormlogger.Interface interface
func (l *GormLogger) Warn(ctx context.Context, msg string, data ...any) {
	if l.LogLevel >= gormlogger.Warn {
		if sessionLogger := sessionLoggerFromContext(ctx); sessionLogger != nil {
			sessionLogger.logSQL(zapcore.WarnLevel, fmt.Sprintf(msg, data...), fileWithLineNum())
			return
		}
		l.Printf(l.warnStr+"%s", fileWithLineNum(), escapeControl(fmt.Sprintf(msg, data...)))
	}
}

// Error implements the gormlogger.Interface interface
func (l *GormLogger) Error(ctx context.Context, msg string, data ...any) {
	if l.LogLevel >= gormlogger.Error {
		if sessionLogger := sessionLoggerFromContext(ctx); sessionLogger != nil {
			sessionLogger.logSQL(zapcore.ErrorLevel, fmt.Sprintf(msg, data...), fileWithLineNum())
			return
		}
		l.Printf(l.errStr+"%s", fileWithLineNum(), escapeControl(fmt.Sprintf(msg, data...)))
	}
}

// ParamsFilter implements gorm.ParamsFilter. ParameterizedQueries works as with
// GORM's default logger; in release mode the values, among them password hashes
// and tokens, are left out as well unless [log] ShowSQLValues is set.
func (l *GormLogger) ParamsFilter(ctx context.Context, sql string, params ...any) (string, []any) {
	hidden := settings.ServerSettings.RunMode == gin.ReleaseMode && !settings.LogSettings.ShowSQLValues
	if l.Config.ParameterizedQueries || hidden {
		return sql, nil
	}
	return sql, params
}

// Trace implements the gormlogger.Interface interface
func (l *GormLogger) Trace(ctx context.Context, begin time.Time, fc func() (string, int64), err error) {
	if l.LogLevel <= gormlogger.Silent {
		return
	}

	elapsed := time.Since(begin)
	sql, affected := fc()
	ms := float64(elapsed.Nanoseconds()) / 1e6
	var rows any = affected
	if affected == -1 {
		rows = "-"
	}

	// The caller location (skipping gorm internal and logger files) is only
	// resolved for statements that are actually logged.
	var caller string
	var logLevel zapcore.Level
	var message string
	sessionLogger := sessionLoggerFromContext(ctx)

	switch {
	case err != nil && l.LogLevel >= gormlogger.Error && (!errors.Is(err, gormlogger.ErrRecordNotFound) || !l.IgnoreRecordNotFoundError):
		caller = fileWithLineNum()
		logLevel = zapcore.ErrorLevel
		if sessionLogger == nil {
			l.Printf(l.traceErrStr, caller, escapeControl(err.Error()), ms, rows, escapeControl(sql))
		}
		message = fmt.Sprintf("[%.3fms] [rows:%v] %s %s", ms, rows, err, sql)
	case elapsed > l.SlowThreshold && l.SlowThreshold != 0 && l.LogLevel >= gormlogger.Warn:
		caller = fileWithLineNum()
		logLevel = zapcore.WarnLevel
		slowLog := fmt.Sprintf("SLOW SQL >= %v", l.SlowThreshold)
		if sessionLogger == nil {
			l.Printf(l.traceWarnStr, caller, slowLog, ms, rows, escapeControl(sql))
		}
		message = fmt.Sprintf("[%.3fms] [rows:%v] %s %s", ms, rows, slowLog, sql)
	case l.LogLevel == gormlogger.Info:
		caller = fileWithLineNum()
		logLevel = zapcore.InfoLevel
		if sessionLogger == nil {
			l.Printf(l.traceStr, caller, ms, rows, escapeControl(sql))
		}
		message = fmt.Sprintf("[%.3fms] [rows:%v] %s", ms, rows, sql)
	}

	if sessionLogger != nil && message != "" {
		sessionLogger.logSQL(logLevel, message, caller)
	}
}

func sessionLoggerFromContext(ctx context.Context) *SessionLogger {
	if ginContext, ok := ctx.(*gin.Context); ok {
		if value, exists := ginContext.Get(CosySessionLoggerKey); exists {
			if sessionLogger, ok := value.(*SessionLogger); ok {
				return sessionLogger
			}
		}
	}

	if sessionLogger, ok := ctx.Value(CosySessionLoggerCtxKey).(*SessionLogger); ok {
		return sessionLogger
	}
	// a session logger attached with c.Set is reachable through the gin-keys
	// snapshot of a detached request context
	if sessionLogger, ok := ctx.Value(CosySessionLoggerKey).(*SessionLogger); ok {
		return sessionLogger
	}

	return nil
}
