package settings

import (
	"fmt"
	"os"
	"strconv"
	"strings"
)

type LogConfig struct {
	// EnableRotate controls whether to use size-based log rotation.
	// Default true to prevent unbounded growth.
	EnableRotate bool

	// EnableFileLog is a flag to enable file logging.
	EnableFileLog bool

	// Dir is the directory to store the log files.
	Dir string

	// FileMode is the permission of the log files in octal, such as "0640"; the
	// quotes are needed in YAML, TOML and JSON. It is applied to existing files
	// too. Empty means 0644; with size-based rotation new files are 0600 then.
	FileMode string

	// EnableDateRotate controls whether to use time-based (daily) log rotation.
	// If enabled, size-based rotation is ignored.
	EnableDateRotate bool

	// MaxSize is the maximum size in megabytes of the log file before it gets
	// rotated. It defaults to 100 megabytes.
	MaxSize int

	// MaxAge is the maximum number of days to retain old log files based on the
	// timestamp encoded in their filename.  Note that a day is defined as 24
	// hours and may not exactly correspond to calendar days due to daylight
	// savings, leap seconds, etc. The default is not to remove old log files
	// based on age.
	MaxAge int

	// MaxBackups is the maximum number of old log files to retain.  The default
	// is to retain all old log files (though MaxAge may still cause them to get
	// deleted.)
	MaxBackups int

	// LocalTime determines if the time used for formatting the timestamps in
	// backup files is the computer's local time.  The default is to use UTC
	// time.

	// Compress determines if the rotated log files should be compressed
	// using gzip. The default is not to perform compression. It only applies to
	// size-based rotation.
	Compress bool

	// ShowSQLValues shows the bound values in SQL logs in release mode too.
	// Debug mode always shows them.
	ShowSQLValues bool
}

// FilePerm returns FileMode as a permission, 0644 when it is empty.
func (c *LogConfig) FilePerm() (os.FileMode, error) {
	if c.FileMode == "" {
		return 0o644, nil
	}
	mode, err := strconv.ParseUint(strings.TrimPrefix(c.FileMode, "0o"), 8, 32)
	if err != nil || mode > 0o777 || mode&0o600 != 0o600 {
		return 0, fmt.Errorf("log FileMode %q is not an octal permission that lets the owner read and write; write it like \"0640\", quoted in YAML", c.FileMode)
	}
	return os.FileMode(mode), nil
}

var LogSettings = &LogConfig{
	EnableRotate: true,
}
