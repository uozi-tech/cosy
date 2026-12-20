package logger

import (
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/uozi-tech/cosy/settings"
	"go.uber.org/zap/zapcore"
)

// setupDateRotate points the log settings at a temporary directory and returns
// the path of its info.log.
func setupDateRotate(t *testing.T, conf settings.LogConfig) string {
	t.Helper()
	old := *settings.LogSettings
	t.Cleanup(func() { *settings.LogSettings = old })

	// Not t.TempDir: lumberjack cleans up in the background and has no way to
	// wait for it, which can race with the removal of the directory.
	dir, err := os.MkdirTemp("", "cosy-log")
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(dir) })

	conf.Dir = dir
	conf.EnableDateRotate = true
	*settings.LogSettings = conf
	return filepath.Join(dir, "info.log")
}

func openDateRotate(t *testing.T, filename string) *dailyRotateWriter {
	t.Helper()
	writer, err := newDailyRotateWriter(filename)
	require.NoError(t, err)
	t.Cleanup(func() { _ = writer.file.Close() })
	return writer
}

func writeLine(t *testing.T, writer *dailyRotateWriter, line string) {
	t.Helper()
	_, err := writer.Write([]byte(line + "\n"))
	require.NoError(t, err)
}

func writeLogFile(t *testing.T, filename, content string, modTime time.Time) {
	t.Helper()
	require.NoError(t, os.WriteFile(filename, []byte(content), 0o644))
	require.NoError(t, os.Chtimes(filename, modTime, modTime))
}

func readLogFile(t *testing.T, filename string) string {
	t.Helper()
	content, err := os.ReadFile(filename)
	require.NoError(t, err)
	return string(content)
}

func backups(t *testing.T, filename string) []string {
	t.Helper()
	matches, err := filepath.Glob(strings.TrimSuffix(filename, ".log") + "-*")
	require.NoError(t, err)
	return matches
}

func TestDateRotate_KeepsYesterdayInABackupAfterRestart(t *testing.T) {
	filename := setupDateRotate(t, settings.LogConfig{})
	yesterday := time.Now().AddDate(0, 0, -1)
	writeLogFile(t, filename, "yesterday\n", yesterday)

	writer := openDateRotate(t, filename)
	writeLine(t, writer, "today 1")
	writeLine(t, writer, "today 2")

	assert.Equal(t, "today 1\ntoday 2\n", readLogFile(t, filename))
	old := backups(t, filename)
	require.Len(t, old, 1)
	assert.Contains(t, old[0], "info-"+yesterday.Format(time.DateOnly))
	assert.Equal(t, "yesterday\n", readLogFile(t, old[0]))
}

func TestDateRotate_AppendsAfterRestartOnTheSameDay(t *testing.T) {
	filename := setupDateRotate(t, settings.LogConfig{})
	writeLogFile(t, filename, "before\n", time.Now())

	writeLine(t, openDateRotate(t, filename), "after")

	assert.Equal(t, "before\nafter\n", readLogFile(t, filename))
	assert.Empty(t, backups(t, filename))
}

func TestDateRotate_RotatesWhenTheDayChangesWhileRunning(t *testing.T) {
	filename := setupDateRotate(t, settings.LogConfig{})
	writer := openDateRotate(t, filename)
	writeLine(t, writer, "three days ago")
	writer.last = time.Now().AddDate(0, 0, -3)

	writeLine(t, writer, "today")

	assert.Equal(t, "today\n", readLogFile(t, filename))
	old := backups(t, filename)
	require.Len(t, old, 1)
	assert.Contains(t, old[0], "info-"+time.Now().AddDate(0, 0, -3).Format(time.DateOnly))
	assert.Equal(t, "three days ago\n", readLogFile(t, old[0]))
}

func TestDateRotate_LeavesNoEmptyBackup(t *testing.T) {
	filename := setupDateRotate(t, settings.LogConfig{})
	writeLogFile(t, filename, "", time.Now().AddDate(0, 0, -3))

	writeLine(t, openDateRotate(t, filename), "first")

	assert.Equal(t, "first\n", readLogFile(t, filename))
	assert.Empty(t, backups(t, filename))
}

func TestDateRotate_KeepsFilesReadableByOthers(t *testing.T) {
	filename := setupDateRotate(t, settings.LogConfig{})
	// The umask applies to this file too.
	reference := filepath.Join(filepath.Dir(filename), "reference")
	writeLogFile(t, reference, "", time.Now())
	want, err := os.Stat(reference)
	require.NoError(t, err)

	writer := openDateRotate(t, filename)
	for _, line := range []string{"yesterday", "today"} {
		writeLine(t, writer, line)
		writer.last = time.Now().AddDate(0, 0, -1)

		got, err := os.Stat(filename)
		require.NoError(t, err)
		assert.Equal(t, want.Mode(), got.Mode(), line)
	}
}

func TestDateRotate_SharedFileIsRotatedByOneProcess(t *testing.T) {
	filename := setupDateRotate(t, settings.LogConfig{})
	writeLogFile(t, filename, "yesterday\n", time.Now().AddDate(0, 0, -1))
	first, second := openDateRotate(t, filename), openDateRotate(t, filename)

	writeLine(t, first, "first 1")
	writeLine(t, second, "second 1")
	writeLine(t, first, "first 2")

	assert.Equal(t, "first 1\nsecond 1\nfirst 2\n", readLogFile(t, filename))
	old := backups(t, filename)
	require.Len(t, old, 1)
	assert.Equal(t, "yesterday\n", readLogFile(t, old[0]))
}

func TestDateRotate_MovesAsideWhatAnotherProcessWroteYesterday(t *testing.T) {
	filename := setupDateRotate(t, settings.LogConfig{})
	writeLogFile(t, filename, "three days ago\n", time.Now().AddDate(0, 0, -3))
	writer := openDateRotate(t, filename)
	require.NoError(t, os.Rename(filename, backupName(filename, time.Now().AddDate(0, 0, -3))))
	writeLogFile(t, filename, "yesterday\n", time.Now().AddDate(0, 0, -1))

	writeLine(t, writer, "today")

	assert.Equal(t, "today\n", readLogFile(t, filename))
	old := backups(t, filename)
	require.Len(t, old, 2)
	assert.Equal(t, "three days ago\n", readLogFile(t, old[0]))
	assert.Equal(t, "yesterday\n", readLogFile(t, old[1]))
}

func TestDateRotate_NeverOverwritesABackup(t *testing.T) {
	filename := setupDateRotate(t, settings.LogConfig{})
	writer := openDateRotate(t, filename)
	yesterday := time.Now().AddDate(0, 0, -1)
	for _, line := range []string{"first", "second", "today"} {
		writeLine(t, writer, line)
		writer.last = yesterday
	}

	old := backups(t, filename)
	require.Len(t, old, 2)
	assert.Equal(t, "first\n", readLogFile(t, old[0]))
	assert.Equal(t, "second\n", readLogFile(t, old[1]))
	assert.Equal(t, "today\n", readLogFile(t, filename))
}

// lumberjack can delete a backup that two processes compress at once, see
// newDailyRotateWriter.
func TestDateRotate_IgnoresCompress(t *testing.T) {
	filename := setupDateRotate(t, settings.LogConfig{Compress: true})
	assert.False(t, openDateRotate(t, filename).file.Compress)
}

func TestDateRotate_KeepsWritingWhenRotationFails(t *testing.T) {
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		t.Skip("needs a directory that refuses renames")
	}
	filename := setupDateRotate(t, settings.LogConfig{})
	writeLogFile(t, filename, "yesterday\n", time.Now().AddDate(0, 0, -1))
	writer := openDateRotate(t, filename)
	dir := filepath.Dir(filename)
	require.NoError(t, os.Chmod(dir, 0o555))
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })

	writeLine(t, writer, "today")

	assert.Equal(t, "yesterday\ntoday\n", readLogFile(t, filename))
}

func TestDateRotate_ReplacesTheSymlinkOfOlderVersions(t *testing.T) {
	filename := setupDateRotate(t, settings.LogConfig{})
	dated := filename + ".20261219"
	writeLogFile(t, dated, "old version\n", time.Now())
	if err := os.Symlink(filepath.Base(dated), filename); err != nil {
		t.Skipf("symlinks are not available: %v", err)
	}

	writeLine(t, openDateRotate(t, filename), "new version")

	info, err := os.Lstat(filename)
	require.NoError(t, err)
	assert.True(t, info.Mode().IsRegular(), "mode %v", info.Mode())
	assert.Equal(t, "new version\n", readLogFile(t, filename))
	assert.Equal(t, "old version\n", readLogFile(t, dated))
}

func TestDateRotate_Retention(t *testing.T) {
	tests := []struct {
		name string
		conf settings.LogConfig
		want []int // ages in days of the backups that stay
	}{
		{"seven days by default", settings.LogConfig{}, []int{1, 3, 6}},
		{"by age", settings.LogConfig{MaxAge: 5}, []int{1, 3}},
		{"by count, regardless of age", settings.LogConfig{MaxBackups: 4}, []int{1, 3, 6, 9}},
		{"by age and count", settings.LogConfig{MaxAge: 30, MaxBackups: 2}, []int{1, 3}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			filename := setupDateRotate(t, tt.conf)
			backup := func(age int) string {
				return backupName(filename, time.Now().AddDate(0, 0, -age))
			}
			want := make([]string, 0, len(tt.want))
			for _, age := range []int{1, 3, 6, 9, 40} {
				name := backup(age)
				writeLogFile(t, name, "old\n", time.Now())
				if len(want) < len(tt.want) && tt.want[len(want)] == age {
					want = append(want, name)
				}
			}

			writeLine(t, openDateRotate(t, filename), "today")

			assert.EventuallyWithT(t, func(c *assert.CollectT) {
				matches, err := filepath.Glob(strings.TrimSuffix(filename, ".log") + "-*")
				require.NoError(c, err)
				assert.ElementsMatch(c, want, matches)
			}, 5*time.Second, 10*time.Millisecond)
		})
	}
}

func TestDateRotate_ConcurrentWritesRotateOnce(t *testing.T) {
	filename := setupDateRotate(t, settings.LogConfig{})
	writeLogFile(t, filename, "yesterday\n", time.Now().AddDate(0, 0, -1))
	writer := openDateRotate(t, filename)

	var wg sync.WaitGroup
	for range 50 {
		wg.Go(func() { _, _ = writer.Write([]byte("today\n")) })
	}
	wg.Wait()

	assert.Equal(t, strings.Repeat("today\n", 50), readLogFile(t, filename))
	assert.Len(t, backups(t, filename), 1)
}

func TestNewFileCores_DateRotateSeparatesLevels(t *testing.T) {
	filename := setupDateRotate(t, settings.LogConfig{MaxAge: 30, MaxBackups: 10})

	cores, err := NewFileCores("debug", zapcore.ErrorLevel, zapcore.DebugLevel)
	require.NoError(t, err)
	require.Len(t, cores, 2)
	require.NoError(t, cores[0].Write(zapcore.Entry{Level: zapcore.ErrorLevel, Message: "broken"}, nil))
	require.NoError(t, cores[1].Write(zapcore.Entry{Level: zapcore.InfoLevel, Message: "fine"}, nil))

	assert.Contains(t, readLogFile(t, filename), `"fine"`)
	assert.Contains(t, readLogFile(t, filepath.Join(filepath.Dir(filename), "error.log")), `"broken"`)
}

func TestNewFileCores_DateRotateReportsAnUnusableFile(t *testing.T) {
	filename := setupDateRotate(t, settings.LogConfig{})
	require.NoError(t, os.Mkdir(filename, fs.ModePerm))

	_, err := NewFileCores("debug", zapcore.ErrorLevel, zapcore.DebugLevel)
	assert.ErrorContains(t, err, "init info log rotator")
}
