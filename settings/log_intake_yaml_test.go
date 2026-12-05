//go:build yaml_settings && !toml_settings && !json_settings

package settings

import "testing"

func TestLogIntakeFromYAMLAndEnv(t *testing.T) {
	checkLogIntakeFileAndEnv(t, "app.yaml", `log_intake:
  url: "http://log-store:9000"
  token: "file-token"
  apilogstoreid: "file-api"
  defaultlogstoreid: "file-default"
  service: "file-service"
  version: "1.2.3"
  source: "file-host"
  maxqueuebytes: 1024
  maxspoolbytes: 2048
  flushtimeoutseconds: 1
`)
}
