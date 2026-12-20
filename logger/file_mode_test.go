package logger

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/uozi-tech/cosy/settings"
	"go.uber.org/zap/zapcore"
)

func fileMode(t *testing.T, filename string) os.FileMode {
	t.Helper()
	info, err := os.Stat(filename)
	if err != nil {
		t.Fatal(err)
	}
	return info.Mode().Perm()
}

func TestLogFileMode(t *testing.T) {
	previous := *settings.LogSettings
	t.Cleanup(func() { *settings.LogSettings = previous })

	for name, conf := range map[string]settings.LogConfig{
		"no rotation":   {},
		"date rotation": {EnableDateRotate: true},
		"size rotation": {EnableRotate: true, MaxSize: 1},
	} {
		for _, c := range []struct {
			setting string
			want    os.FileMode
		}{{"", 0o644}, {"0640", 0o640}, {"600", 0o600}, {"0o664", 0o664}} {
			if c.setting == "" && name == "size rotation" {
				c.want = 0o600 // lumberjack's own default
			}
			dir := t.TempDir()
			conf.Dir, conf.FileMode = dir, c.setting
			*settings.LogSettings = conf
			// A file from before the setting was changed.
			if c.setting != "" {
				if err := os.WriteFile(filepath.Join(dir, "error.log"), nil, 0o644); err != nil {
					t.Fatal(err)
				}
			}
			cores, err := NewFileCores("release", zapcore.ErrorLevel, zapcore.InfoLevel)
			if err != nil {
				t.Fatal(err)
			}
			for _, core := range cores {
				if err := core.Write(zapcore.Entry{Level: zapcore.ErrorLevel, Message: "x"}, nil); err != nil {
					t.Fatal(err)
				}
			}
			for _, file := range []string{"info.log", "error.log"} {
				if got := fileMode(t, filepath.Join(dir, file)); got != c.want {
					t.Errorf("%s, FileMode %q: %s is %o, want %o", name, c.setting, file, got, c.want)
				}
			}
		}
	}

	for _, bad := range []string{"rw", "0999", "01777", "-1", "0"} {
		*settings.LogSettings = settings.LogConfig{Dir: t.TempDir(), FileMode: bad}
		if _, err := NewFileCores("release", zapcore.ErrorLevel, zapcore.InfoLevel); err == nil {
			t.Errorf("FileMode %q was accepted", bad)
		}
	}
}

func TestLogFileModeSurvivesDateRotation(t *testing.T) {
	filename := setupDateRotate(t, settings.LogConfig{FileMode: "0600"})
	writeLogFile(t, filename, "yesterday\n", time.Now().AddDate(0, 0, -1))
	writeLine(t, openDateRotate(t, filename), "today")
	files := append(backups(t, filename), filename)
	if len(files) != 2 {
		t.Fatalf("%v", files)
	}
	for _, file := range files {
		if got := fileMode(t, file); got != 0o600 {
			t.Errorf("%s is %o", filepath.Base(file), got)
		}
	}
}
