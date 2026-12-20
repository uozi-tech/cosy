package logger

import (
	"context"
	"io"
	"log"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/uozi-tech/cosy/settings"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

func TestSQLValuesAreHiddenInReleaseMode(t *testing.T) {
	mode := settings.ServerSettings.RunMode
	t.Cleanup(func() { settings.ServerSettings.RunMode = mode })

	quiet := log.New(io.Discard, "", 0)
	shown := func(config gormlogger.Config) bool {
		var l gormlogger.Interface = NewGormLogger(quiet, config)
		// cosy.InitDB works with the copy LogMode returns.
		l = l.LogMode(gormlogger.Warn)
		sql, params := l.(gorm.ParamsFilter).ParamsFilter(context.Background(), "UPDATE users SET password = ?", "hash")
		if sql != "UPDATE users SET password = ?" {
			t.Errorf("SQL changed: %s", sql)
		}
		return len(params) == 1
	}

	settings.ServerSettings.RunMode = gin.ReleaseMode
	if shown(gormlogger.Config{}) {
		t.Error("release mode shows the values")
	}
	settings.LogSettings.ShowSQLValues = true
	if !shown(gormlogger.Config{}) {
		t.Error("ShowSQLValues is ignored")
	}
	settings.LogSettings.ShowSQLValues = false
	settings.ServerSettings.RunMode = gin.DebugMode
	if !shown(gormlogger.Config{}) {
		t.Error("debug mode hides the values")
	}
	if shown(gormlogger.Config{ParameterizedQueries: true}) {
		t.Error("ParameterizedQueries is ignored")
	}
}

// GORM writes $1 as $1$ when it is not given the value.
func TestHiddenSQLValuesLeaveThePlaceholders(t *testing.T) {
	mode := settings.ServerSettings.RunMode
	t.Cleanup(func() { settings.ServerSettings.RunMode = mode })
	settings.ServerSettings.RunMode = gin.ReleaseMode

	writer := &printfRecorder{}
	l := NewGormLogger(writer, gormlogger.Config{LogLevel: gormlogger.Info})
	sql, params := l.ParamsFilter(context.Background(), "UPDATE users SET password = $1 WHERE id = $12", "hash", 1)
	l.Trace(context.Background(), time.Now(), func() (string, int64) {
		return gormlogger.ExplainSQL(sql, regexp.MustCompile(`\$(\d+)`), "'", params...), 1
	}, nil)
	if out := writer.out.String(); !strings.HasSuffix(out, "UPDATE users SET password = $1 WHERE id = $12") {
		t.Error(out)
	}
}
