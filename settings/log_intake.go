package settings

import (
	"os"
	"time"
)

// LogIntake configures the direct writer that sends the API audit log and
// the run log to a log-store intake (POST /intake/v1/logs) instead
// of, or next to, Aliyun SLS. It is independent of [sls]: with both
// configured every record goes both ways, which is how a shadow store is
// compared against the SLS one before the switch.
type LogIntake struct {
	// URL is the log-store base address, without the intake path.
	URL string
	// Token is the bearer token api-go issued for the stores below. It is
	// only ever put in the Authorization header.
	Token             string `json:"-" protected:"true"`
	APILogStoreID     string
	DefaultLogStoreID string
	Service           string
	Version           string
	// Source is the host recorded for each batch; empty means the hostname,
	// as with [sls] Source.
	Source string
	// SpoolDir keeps batches the sender could not deliver in time (memory cap
	// reached, shutdown) on disk and resends them on the next start. Empty
	// means nothing is written to disk and such batches are dropped.
	SpoolDir string
	// MaxQueueBytes caps the records held in memory per log store before
	// they are spooled or, without SpoolDir, the oldest are dropped. 0 uses
	// DefaultLogIntakeMaxQueueBytes.
	MaxQueueBytes int64
	// MaxSpoolBytes caps the spool of each log store; past it the oldest
	// spooled batches are deleted. 0 uses DefaultLogIntakeMaxSpoolBytes.
	MaxSpoolBytes int64
	// FlushTimeoutSeconds bounds how long logger.Sync (and a repeated
	// logger.Init) keeps sending before spooling or dropping what is left.
	// 0 or negative uses DefaultLogIntakeFlushTimeout.
	FlushTimeoutSeconds int
}

const (
	DefaultLogIntakeMaxQueueBytes int64 = 32 << 20
	DefaultLogIntakeMaxSpoolBytes int64 = 512 << 20
	// DefaultLogIntakeFlushTimeout stays well under the default Kubernetes
	// grace period together with [server] ShutdownTimeoutSeconds (15s): the
	// HTTP drain runs first and logger.Sync after it.
	DefaultLogIntakeFlushTimeout = 5 * time.Second
)

var LogIntakeSettings = &LogIntake{}

// Enable reports whether the direct writer has what it needs to send at
// least one of the two streams.
func (s *LogIntake) Enable() bool {
	return s.URL != "" &&
		s.Token != "" &&
		s.Service != "" &&
		(s.APILogStoreID != "" || s.DefaultLogStoreID != "")
}

// GetSource returns Source, or the hostname when it is empty.
func (s *LogIntake) GetSource() string {
	if s.Source != "" {
		return s.Source
	}
	hostname, err := os.Hostname()
	if err != nil {
		return ""
	}
	return hostname
}

// QueueLimit returns the effective per-store memory cap.
func (s *LogIntake) QueueLimit() int64 {
	if s.MaxQueueBytes > 0 {
		return s.MaxQueueBytes
	}
	return DefaultLogIntakeMaxQueueBytes
}

// SpoolLimit returns the effective per-store spool cap.
func (s *LogIntake) SpoolLimit() int64 {
	if s.MaxSpoolBytes > 0 {
		return s.MaxSpoolBytes
	}
	return DefaultLogIntakeMaxSpoolBytes
}

// FlushTimeout returns the effective shutdown flush budget.
func (s *LogIntake) FlushTimeout() time.Duration {
	if s.FlushTimeoutSeconds > 0 {
		return time.Duration(s.FlushTimeoutSeconds) * time.Second
	}
	return DefaultLogIntakeFlushTimeout
}
