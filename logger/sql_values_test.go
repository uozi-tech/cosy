package logger

import (
	"context"
	"io"
	"log"
	"testing"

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
