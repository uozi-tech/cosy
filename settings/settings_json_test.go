//go:build json_settings && !toml_settings && !yaml_settings

package settings

import (
	"encoding/json"
	"os"
	"testing"
	"time"
	"uuid"

	"github.com/stretchr/testify/assert"
)

func TestIntegration(t *testing.T) {
	ConfPath = "app.testing.json"
	tmpPath := ConfPath + ".tmp"

	file, err := os.Create(ConfPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		_ = os.Remove(ConfPath)
		_ = os.Remove(tmpPath)
	})

	Init("app.testing.json")

	jwtSecret := uuid.New().String()

	AppSettings.JwtSecret = jwtSecret
	AppSettings.PageSize = 20

	ServerSettings.Host = "127.0.0.1"
	ServerSettings.Port = 8080
	ServerSettings.RunMode = "debug"

	DataBaseSettings.Host = "127.0.0.1"
	DataBaseSettings.Port = 3306
	DataBaseSettings.User = "root"
	DataBaseSettings.Password = "123456"
	DataBaseSettings.Name = "test"

	RedisSettings.DB = 0
	RedisSettings.Addr = "127.0.0.1:6379"
	RedisSettings.Password = jwtSecret

	SonyflakeSettings.MachineID = 1
	SonyflakeSettings.StartTime = time.Date(2024, 6, 19, 0, 0, 0, 0, time.UTC)

	type wechat = struct {
		AppID          string
		AppSecret      string
		Token          string
		EncodingAESKey string
	}

	var wechatSettings = map[string]wechat{}

	Register("wechat", &wechatSettings)

	wechatSettings["mini_program"] = wechat{
		AppID:          "wx1234567890",
		AppSecret:      "wx1234567890",
		Token:          "wx1234567890",
		EncodingAESKey: "wx1234567890",
	}

	wechatSettings["my"] = wechat{
		AppID:          "wx1234567890",
		AppSecret:      "wx1234567890",
		Token:          "wx1234567890",
		EncodingAESKey: "wx1234567890",
	}

	err = Save()
	if err != nil {
		t.Fatal(err)
	}

	AppSettings.JwtSecret = ""
	AppSettings.PageSize = 0
	ServerSettings.Host = ""
	ServerSettings.Port = 0
	ServerSettings.RunMode = ""
	DataBaseSettings.Host = ""
	DataBaseSettings.Port = 0
	DataBaseSettings.User = ""
	DataBaseSettings.Password = ""
	DataBaseSettings.Name = ""
	RedisSettings.DB = 0
	RedisSettings.Addr = ""
	RedisSettings.Password = ""
	SonyflakeSettings.MachineID = 0
	SonyflakeSettings.StartTime = time.Time{}
	wechatSettings = map[string]wechat{}

	Reload()

	assert := assert.New(t)

	assert.Equal("app.testing.json", ConfPath)
	assert.True(os.IsNotExist(func() error {
		_, err := os.Stat(tmpPath)
		return err
	}()))
	assert.Equal(jwtSecret, AppSettings.JwtSecret)
	assert.Equal(20, AppSettings.PageSize)
	assert.Equal("127.0.0.1", ServerSettings.Host)
	assert.Equal(uint(8080), ServerSettings.Port)
	assert.Equal("debug", ServerSettings.RunMode)
	assert.Equal("127.0.0.1", DataBaseSettings.Host)
	assert.Equal(uint(3306), DataBaseSettings.Port)
	assert.Equal("root", DataBaseSettings.User)
	assert.Equal("123456", DataBaseSettings.Password)
	assert.Equal("test", DataBaseSettings.Name)
	assert.Equal(0, RedisSettings.DB)
	assert.Equal("127.0.0.1:6379", RedisSettings.Addr)
	assert.Equal(jwtSecret, RedisSettings.Password)

	assert.Equal(time.Date(2024, 6, 19, 0, 0, 0, 0, time.UTC), SonyflakeSettings.StartTime)
	assert.Equal(int(1), SonyflakeSettings.MachineID)

	assert.Equal("wx1234567890", wechatSettings["mini_program"].AppID)
	assert.Equal("wx1234567890", wechatSettings["my"].AppID)
}

const testFileName = "app.json"

// testSection renders one section of string values in the build's format.
func testSection(name string, values ...[2]string) string {
	fields := map[string]string{}
	for _, kv := range values {
		fields[kv[0]] = kv[1]
	}
	content, _ := json.Marshal(map[string]any{name: fields})
	return string(content)
}
