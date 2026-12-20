package logger

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/uozi-tech/cosy/settings"
	"go.uber.org/zap/zapcore"
	"gopkg.in/natefinch/lumberjack.v2"
)

func GetFileEncoder(mode string) zapcore.Encoder {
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
		EncodeLevel:    zapcore.CapitalLevelEncoder,
		EncodeTime:     zapcore.ISO8601TimeEncoder,
		EncodeDuration: zapcore.StringDurationEncoder,
		EncodeCaller:   encoderCaller,
	}
	encoderConfig.EncodeTime = zapcore.TimeEncoderOfLayout(time.DateTime + ".000")

	return zapcore.NewJSONEncoder(encoderConfig)
}

// NewFileCores builds zap cores with rotation support.
// Error and above go to error.log; lower levels go to info.log.
func NewFileCores(mode string, highPriority, lowPriority zapcore.LevelEnabler) ([]zapcore.Core, error) {
	if err := os.MkdirAll(settings.LogSettings.Dir, 0755); err != nil {
		return nil, fmt.Errorf("create log directory: %w", err)
	}

	encoder := GetFileEncoder(mode)

	var (
		errorSyncer zapcore.WriteSyncer
		infoSyncer  zapcore.WriteSyncer
		err         error
	)

	if settings.LogSettings.EnableDateRotate {
		errorWriter, err := newDailyRotateWriter(filepath.Join(settings.LogSettings.Dir, "error.log"))
		if err != nil {
			return nil, fmt.Errorf("init error log rotator: %w", err)
		}
		infoWriter, err := newDailyRotateWriter(filepath.Join(settings.LogSettings.Dir, "info.log"))
		if err != nil {
			return nil, fmt.Errorf("init info log rotator: %w", err)
		}
		errorSyncer = zapcore.AddSync(errorWriter)
		infoSyncer = zapcore.AddSync(infoWriter)
	} else if settings.LogSettings.EnableRotate {
		errorSyncer, err = newRotateWriteSyncer(filepath.Join(settings.LogSettings.Dir, "error.log"))
		if err != nil {
			return nil, fmt.Errorf("open error log file: %w", err)
		}
		infoSyncer, err = newRotateWriteSyncer(filepath.Join(settings.LogSettings.Dir, "info.log"))
		if err != nil {
			return nil, fmt.Errorf("open info log file: %w", err)
		}
	} else {
		errorSyncer, err = newPlainWriteSyncer(filepath.Join(settings.LogSettings.Dir, "error.log"))
		if err != nil {
			return nil, fmt.Errorf("open error log file: %w", err)
		}
		infoSyncer, err = newPlainWriteSyncer(filepath.Join(settings.LogSettings.Dir, "info.log"))
		if err != nil {
			return nil, fmt.Errorf("open info log file: %w", err)
		}
	}

	errorCore := zapcore.NewCore(
		encoder,
		errorSyncer,
		highPriority,
	)

	infoCore := zapcore.NewCore(
		encoder,
		infoSyncer,
		lowPriority,
	)

	return []zapcore.Core{errorCore, infoCore}, nil
}

// openLogFile opens filename for appending and creates it if needed. A FileMode
// in the settings also applies to a file that exists, and whatever the umask.
func openLogFile(filename string) (*os.File, error) {
	perm, err := settings.LogSettings.FilePerm()
	if err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filename, os.O_CREATE|os.O_WRONLY|os.O_APPEND, perm)
	if err != nil || settings.LogSettings.FileMode == "" {
		return f, err
	}
	info, err := f.Stat()
	if err == nil && info.Mode().Perm() != perm {
		err = f.Chmod(perm)
	}
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	return f, nil
}

func newRotateWriteSyncer(filename string) (zapcore.WriteSyncer, error) {
	// lumberjack creates the file as 0600 and gives each new one the mode of
	// the one before.
	if settings.LogSettings.FileMode != "" {
		f, err := openLogFile(filename)
		if err != nil {
			return nil, err
		}
		_ = f.Close()
	}
	return zapcore.AddSync(&lumberjack.Logger{
		Filename:   filename,
		MaxSize:    settings.LogSettings.MaxSize,
		MaxBackups: settings.LogSettings.MaxBackups,
		MaxAge:     settings.LogSettings.MaxAge,
		LocalTime:  true,
		Compress:   settings.LogSettings.Compress,
	}), nil
}

func newPlainWriteSyncer(filename string) (zapcore.WriteSyncer, error) {
	f, err := openLogFile(filename)
	if err != nil {
		return nil, err
	}
	return zapcore.AddSync(f), nil
}

// defaultDateRotateMaxAge is how many days date rotation keeps old files when
// neither MaxAge nor MaxBackups is set.
const defaultDateRotateMaxAge = 7

// lumberjackTimeLayout is the timestamp lumberjack expects in the name of a
// backup. Files named otherwise are never removed by it.
const lumberjackTimeLayout = "2006-01-02T15-04-05.000"

// dailyRotateWriter moves the log file aside on the first write of a new local
// day. lumberjack only rotates by size, so that is done here, while removing
// old backups is left to lumberjack.
type dailyRotateWriter struct {
	mu   sync.Mutex
	file *lumberjack.Logger
	// opened identifies the file being written, to notice when another process
	// has rotated it.
	opened os.FileInfo
	// last is when the file was last written, zero while it has no content.
	last time.Time
}

func (w *dailyRotateWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	now := time.Now()
	if !w.last.IsZero() && !sameDay(w.last, now) {
		// A failed rotation must not lose the entry: the write below reopens
		// the file, and the next day tries again.
		if err := w.rotate(now); err != nil {
			fmt.Fprintf(os.Stderr, "rotate log file %s: %v\n", w.file.Filename, err)
		}
	}
	w.last = now

	return w.file.Write(p)
}

// rotate leaves w.file closed, so the next write opens whatever is at the path.
func (w *dailyRotateWriter) rotate(now time.Time) error {
	if err := w.file.Close(); err != nil {
		return err
	}

	info, err := os.Stat(w.file.Filename)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	if err == nil && info.Size() > 0 {
		last := w.last
		if !os.SameFile(info, w.opened) {
			// Another process has rotated already; its file is only moved
			// aside if that was on an earlier day.
			last = info.ModTime()
		}
		if !sameDay(last, now) {
			backup := backupName(w.file.Filename, last)
			for fileExists(backup) {
				last = last.Add(time.Millisecond)
				backup = backupName(w.file.Filename, last)
			}
			if err := os.Rename(w.file.Filename, backup); err != nil {
				return err
			}
		}
	}

	return w.open()
}

// open creates the log file if needed and records which file it is. lumberjack
// would create it as 0600, out of reach of log collectors.
func (w *dailyRotateWriter) open() error {
	f, err := openLogFile(w.file.Filename)
	if err != nil {
		return err
	}
	defer f.Close()

	w.opened, err = f.Stat()
	return err
}

func fileExists(filename string) bool {
	_, err := os.Lstat(filename)
	return err == nil
}

func sameDay(a, b time.Time) bool {
	return a.Format(time.DateOnly) == b.Format(time.DateOnly)
}

// backupName names a backup after the last write to it, so that the date in the
// name is the date of its content.
func backupName(filename string, last time.Time) string {
	ext := filepath.Ext(filename)
	return strings.TrimSuffix(filename, ext) + "-" + last.Format(lumberjackTimeLayout) + ext
}

func newDailyRotateWriter(filename string) (*dailyRotateWriter, error) {
	// Up to v1.37 the log file was a symlink to a dated file. Writing through
	// it would append to that file, and rotating would only rename the link.
	if info, err := os.Lstat(filename); err == nil && info.Mode()&os.ModeSymlink != 0 {
		if err := os.Remove(filename); err != nil {
			return nil, err
		}
	}

	maxAge := settings.LogSettings.MaxAge
	if maxAge <= 0 && settings.LogSettings.MaxBackups <= 0 {
		maxAge = defaultDateRotateMaxAge
	}

	// Compress stays off: when two processes share the directory, lumberjack
	// can compress the same backup twice at once and delete both copies.
	writer := &dailyRotateWriter{file: &lumberjack.Logger{
		Filename:   filename,
		MaxSize:    math.MaxInt32, // in megabytes: never rotate by size
		MaxBackups: settings.LogSettings.MaxBackups,
		MaxAge:     maxAge,
		LocalTime:  true,
	}}
	if err := writer.open(); err != nil {
		return nil, err
	}
	if writer.opened.Size() > 0 {
		writer.last = writer.opened.ModTime()
	}

	return writer, nil
}
