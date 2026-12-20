//go:build !toml_settings && !yaml_settings && !json_settings

package settings

import "testing"

func TestLogIntakeFromIniAndEnv(t *testing.T) {
	checkLogIntakeFileAndEnv(t, "app.ini", `[log_intake]
URL = http://log-store:9000
Token = file-token
APILogStoreID = file-api
DefaultLogStoreID = file-default
Service = file-service
Version = 1.2.3
Source = file-host
MaxQueueBytes = 1024
MaxSpoolBytes = 2048
FlushTimeoutSeconds = 1
`)
}

func TestLogFromIniAndEnv(t *testing.T) {
	checkLogFileAndEnv(t, "app.ini", `[log]
FileMode = 0640
ShowSQLValues = true

[sls]
FlushTimeoutSeconds = 7
`)
}
