package debug

import (
	"sync"
)

var (
	autoInitOnce sync.Once
	autoInited   bool
)

// AutoInit initializes the debug system with the default configuration, unless
// InitDebugSystem has been called before
// This will be called when the debug routes are registered
func AutoInit() {
	autoInitOnce.Do(func() {
		if IsMonitoringEnabled() {
			return
		}
		if err := InitDebugSystem(GetDefaultMonitorConfig()); err == nil {
			autoInited = true
		}
	})
}

// IsAutoInited returns whether auto initialization was successful
func IsAutoInited() bool {
	return autoInited
}
