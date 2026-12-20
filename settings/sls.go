package settings

import (
	"os"
	"time"

	"github.com/uozi-tech/cosy/sls"
)

type SLS struct {
	AccessKeyId         string
	AccessKeySecret     string `json:"-" protected:"true"`
	EndPoint            string
	ProjectName         string
	APILogStoreName     string
	DefaultLogStoreName string
	Source              string
	// FlushTimeoutSeconds bounds how long logger.Sync (and a repeated
	// logger.Init) keeps sending before dropping what is left. 0 or negative
	// uses DefaultSLSFlushTimeout.
	FlushTimeoutSeconds int
}

// DefaultSLSFlushTimeout matches DefaultLogIntakeFlushTimeout; both flush at
// the same time.
const DefaultSLSFlushTimeout = 5 * time.Second

var SLSSettings = &SLS{}

func (s *SLS) Enable() bool {
	return s.AccessKeyId != "" &&
		s.AccessKeySecret != "" &&
		s.EndPoint != "" &&
		s.ProjectName != "" &&
		s.APILogStoreName != "" &&
		s.DefaultLogStoreName != ""
}

// FlushTimeout returns the effective shutdown flush budget.
func (s *SLS) FlushTimeout() time.Duration {
	if s.FlushTimeoutSeconds > 0 {
		return time.Duration(s.FlushTimeoutSeconds) * time.Second
	}
	return DefaultSLSFlushTimeout
}

func (s *SLS) GetSource() string {
	if s.Source != "" {
		return s.Source
	}

	hostname, err := os.Hostname()
	if err != nil {
		return ""
	}

	return hostname
}

func (s *SLS) GetCredentials() sls.Credentials {
	return sls.Credentials{
		AccessKeyID:     s.AccessKeyId,
		AccessKeySecret: s.AccessKeySecret,
	}
}
