package logger

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	gormlogger "gorm.io/gorm/logger"
)

func TestConsoleEntriesStayOnOneLine(t *testing.T) {
	for _, mode := range []string{gin.DebugMode, gin.ReleaseMode} {
		console := captureConsole(t)
		Init(mode)
		forged := "bob\n2026-12-20 10:00:00.000\tINFO\tmain.go:1\tadmin logged in\r\x1b[2K\u009b1mtail\n"
		Infof("login failed: %s", forged)
		NewSessionLogger(context.Background()).Error("session: ", forged)
		Info("plain 中文 🎉\ttab")
		GetLogger().With("from", "a\u0085b\x7f").Infow("fields", "user", "c\u009b1m\u2028\x1b[2K\n")

		out := console()
		lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
		if len(lines) != 4 {
			t.Fatalf("%s: 4 entries on %d lines:\n%s", mode, len(lines), out)
		}
		if !strings.Contains(lines[0], `login failed: bob\n2026-12-20 10:00:00.000`+"\t") || !strings.HasSuffix(lines[0], `logged in\r\x1b[2K\u009b1mtail`) {
			t.Errorf("%s: %q", mode, lines[0])
		}
		if !strings.HasSuffix(lines[2], "plain 中文 🎉\ttab") {
			t.Errorf("%s: an ordinary message changed: %q", mode, lines[2])
		}
		if strings.ContainsAny(lines[3], "\u0085\u009b\u2028\x7f") || !strings.Contains(lines[3], `"a\u0085b\x7f"`) {
			t.Errorf("%s: control characters in the fields: %q", mode, lines[3])
		}
	}
}

type printfRecorder struct{ out strings.Builder }

func (p *printfRecorder) Printf(format string, args ...any) {
	p.out.WriteString(strings.TrimSpace(format))
	for _, arg := range args {
		if s, ok := arg.(interface{ Error() string }); ok {
			arg = s.Error()
		}
		if s, ok := arg.(string); ok {
			p.out.WriteString("|" + s)
		}
	}
}

// Without a request the SQL goes to the writer directly.
func TestGormLoggerEscapesWhatItPrints(t *testing.T) {
	forged := "x'\n2026/12/20 10:00:00 forged"
	for name, err := range map[string]error{"info": nil, "error": errors.New("invalid value " + forged)} {
		for _, rows := range []int64{-1, 1} {
			writer := &printfRecorder{}
			log := NewGormLogger(writer, gormlogger.Config{LogLevel: gormlogger.Info})
			log.Trace(context.Background(), time.Now(), func() (string, int64) { return "SELECT '" + forged, rows }, err)
			if out := writer.out.String(); strings.Contains(out, "\n2026") || !strings.Contains(out, `\n2026`) {
				t.Errorf("%s: %q", name, out)
			}
		}
	}
	writer := &printfRecorder{}
	log := NewGormLogger(writer, gormlogger.Config{LogLevel: gormlogger.Info, SlowThreshold: time.Nanosecond})
	log.Trace(context.Background(), time.Now().Add(-time.Second), func() (string, int64) { return "SELECT '" + forged, 1 }, nil)
	log.Info(context.Background(), "%s", forged)
	log.Warn(context.Background(), "%s", forged)
	log.Error(context.Background(), "%s", forged)
	if out := writer.out.String(); strings.Contains(out, "\n2026") || strings.Count(out, `\n2026`) != 4 {
		t.Errorf("%q", out)
	}
}
