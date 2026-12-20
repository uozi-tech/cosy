//go:build toml_settings && !yaml_settings && !json_settings

package settings

import "testing"

func TestLogIntakeFromTOMLAndEnv(t *testing.T) {
	checkLogIntakeFileAndEnv(t, "app.toml", `[log_intake]
URL = "http://log-store:9000"
Token = "file-token"
APILogStoreID = "file-api"
DefaultLogStoreID = "file-default"
Service = "file-service"
Version = "1.2.3"
Source = "file-host"
MaxQueueBytes = 1024
MaxSpoolBytes = 2048
FlushTimeoutSeconds = 1
`)
}

func TestLogFromTOMLAndEnv(t *testing.T) {
	checkLogFileAndEnv(t, "app.toml", `[log]
FileMode = "0640"
ShowSQLValues = true

[sls]
FlushTimeoutSeconds = 7
`)
}
