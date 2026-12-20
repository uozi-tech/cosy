//go:build !toml_settings && !yaml_settings && !json_settings

package settings

import (
	"os"
	"testing"
	"time"
	"uuid"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestIntegration(t *testing.T) {
	ConfPath = "app.testing.ini"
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

	Init("app.testing.ini")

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

	err = Save()
	if err != nil {
		t.Fatal(err)
	}

	Reload()

	assert := assert.New(t)

	assert.NotNil(Conf)
	assert.Equal("app.testing.ini", ConfPath)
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
}

const testFileName = "app.ini"

// testSection renders one section of string values in the build's format.
func testSection(name string, values ...[2]string) string {
	content := "[" + name + "]\n"
	for _, kv := range values {
		content += kv[0] + " = " + kv[1] + "\n"
	}
	return content
}

func TestSaveReturnsAnErrorForAnUnsupportedType(t *testing.T) {
	confPath := useSettings(t, "[app]\nPageSize = 20\n")
	Init(confPath)
	Register("unsupported", &struct{ Labels map[string]string }{})
	t.Cleanup(func() { sections.Delete("unsupported") })

	before := readFile(t, confPath)
	assert.Error(t, Save())
	assert.Equal(t, before, readFile(t, confPath))
}

func TestSaveKeepsWhatItDoesNotKnow(t *testing.T) {
	confPath := useSettings(t, "; about the app\n[app]\n# how many\nPageSize = 20\nUnknown = kept\n\n[other]\nDir = `C:\\logs\\`\nAlso = kept\n")
	Init(confPath)
	AppSettings.PageSize = 30
	require.NoError(t, Save())

	content := readFile(t, confPath)
	assert.Contains(t, content, "; about the app")
	assert.Contains(t, content, "# how many")
	assert.NotNil(t, Conf)
	assert.Equal(t, "30", Conf.Section("app").Key("PageSize").Value())
	assert.Equal(t, "kept", Conf.Section("app").Key("Unknown").Value())
	assert.Equal(t, `C:\logs\`, Conf.Section("other").Key("Dir").Value())
	assert.Equal(t, "kept", Conf.Section("other").Key("Also").Value())
}

func TestSaveWritesEmptiedValues(t *testing.T) {
	type lists struct {
		Names []string
		Title string
	}
	section := &lists{}
	Register("lists", section)
	t.Cleanup(func() { sections.Delete("lists") })

	confPath := useSettings(t, "[lists]\nNames = a,b\nTitle = one\nTitle = two\n")
	Init(confPath)
	assert.Equal(t, lists{Names: []string{"a", "b"}, Title: "one"}, *section)

	section.Names, section.Title = nil, ""
	require.NoError(t, Save())
	Init(confPath)
	assert.Equal(t, lists{}, *section)

	section.Names = []string{"a,b", `c\`}
	require.NoError(t, Save())
	section.Names = nil
	Init(confPath)
	assert.Equal(t, []string{"a,b", `c\`}, section.Names)
}
