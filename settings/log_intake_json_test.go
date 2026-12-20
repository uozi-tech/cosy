//go:build json_settings && !toml_settings && !yaml_settings

package settings

import "testing"

func TestLogIntakeFromJSONAndEnv(t *testing.T) {
	checkLogIntakeFileAndEnv(t, "app.json", `{"log_intake": {
  "URL": "http://log-store:9000",
  "Token": "file-token",
  "APILogStoreID": "file-api",
  "DefaultLogStoreID": "file-default",
  "Service": "file-service",
  "Version": "1.2.3",
  "Source": "file-host",
  "MaxQueueBytes": 1024,
  "MaxSpoolBytes": 2048,
  "FlushTimeoutSeconds": 1
}}`)
}

func TestLogFromJSONAndEnv(t *testing.T) {
	checkLogFileAndEnv(t, "app.json", `{
  "log": {"FileMode": "0640", "ShowSQLValues": true},
  "sls": {"FlushTimeoutSeconds": 7}
}`)
}
