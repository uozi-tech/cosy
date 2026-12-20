package settings

import (
	"encoding/json"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// useSettings points the package at a config file with the given content and
// puts the built-in sections the tests touch back afterwards. An empty content
// still creates the file.
func useSettings(t *testing.T, content string) string {
	t.Helper()
	app, server, database := *AppSettings, *ServerSettings, *DataBaseSettings
	t.Cleanup(func() { *AppSettings, *ServerSettings, *DataBaseSettings = app, server, database })
	*DataBaseSettings = DataBase{}
	SetEnvPrefix("")

	confPath := filepath.Join(t.TempDir(), testFileName)
	require.NoError(t, os.WriteFile(confPath, []byte(content), 0o600))
	return confPath
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	content, err := os.ReadFile(path)
	require.NoError(t, err)
	return string(content)
}

func TestSecretsAreNotInJSON(t *testing.T) {
	for name, section := range map[string]any{
		"app":      &App{PageSize: 20, JwtSecret: "top-secret"},
		"database": &DataBase{Host: "db", Password: "top-secret"},
		"redis":    &RedisConfig{Addr: "redis", Password: "top-secret"},
		"sls":      &SLS{AccessKeyId: "id", AccessKeySecret: "top-secret"},
		"intake":   &LogIntake{URL: "http://intake", Token: "top-secret"},
	} {
		content, err := json.Marshal(section)
		require.NoError(t, err)
		assert.NotContains(t, string(content), "top-secret", name)
		assert.NotContains(t, string(content), `"-"`, name)
	}
}

func TestSecretsAreLoadedAndSaved(t *testing.T) {
	type vendor struct {
		Endpoint  string
		AccessKey string `json:"-"`
	}
	custom := &vendor{}
	Register("vendor", custom)
	t.Cleanup(func() { sections.Delete("vendor") })

	confPath := useSettings(t, testSection("database", [2]string{"Password", "db-secret"}))
	Init(confPath)
	assert.Equal(t, "db-secret", DataBaseSettings.Password)

	AppSettings.JwtSecret = "jwt-secret"
	custom.AccessKey = "vendor-secret"
	require.NoError(t, Save())

	AppSettings.JwtSecret, DataBaseSettings.Password, custom.AccessKey = "", "", ""
	Init(confPath)
	assert.Equal(t, "jwt-secret", AppSettings.JwtSecret)
	assert.Equal(t, "db-secret", DataBaseSettings.Password)
	assert.Equal(t, "vendor-secret", custom.AccessKey)
}

func TestSaveLeavesOutValuesFromTheEnvironment(t *testing.T) {
	confPath := useSettings(t, testSection("database", [2]string{"Host", "file-host"}, [2]string{"User", "file-user"}))
	t.Setenv("DATABASE_HOST", "env-host")
	t.Setenv("DATABASE_USER", "env-user")
	t.Setenv("DATABASE_PASSWORD", "env-secret")
	Init(confPath)

	DataBaseSettings.Name = "changed-name"
	DataBaseSettings.User = "changed-user"
	require.NoError(t, Save())

	content := readFile(t, confPath)
	assert.NotContains(t, content, "env-")
	assert.Contains(t, content, "file-host")
	assert.Contains(t, content, "changed-name")
	assert.Contains(t, content, "changed-user", "a value changed at runtime is the application's, not the environment's")

	assert.Equal(t, "env-host", DataBaseSettings.Host)
	assert.Equal(t, "changed-user", DataBaseSettings.User)
	assert.Equal(t, "env-secret", DataBaseSettings.Password)

	// Loading again must not take what the environment left in the structs for
	// what the file says.
	Init(confPath)
	assert.Equal(t, "env-user", DataBaseSettings.User)
	require.NoError(t, Save())
	content = readFile(t, confPath)
	assert.NotContains(t, content, "env-")
	assert.Contains(t, content, "file-host")
	assert.Contains(t, content, "changed-user")
}

func TestReloadKeepsValuesFromTheEnvironment(t *testing.T) {
	confPath := useSettings(t, testSection("database", [2]string{"Host", "file-host"}))
	t.Setenv("DATABASE_HOST", "env-host")
	Init(confPath)

	require.NoError(t, Reload())
	assert.Equal(t, "env-host", DataBaseSettings.Host)
}

func TestSaveKeepsTheFileMode(t *testing.T) {
	confPath := useSettings(t, "")
	require.NoError(t, os.Chmod(confPath, 0o640))
	Init(confPath)
	require.NoError(t, Save())

	info, err := os.Stat(confPath)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o640), info.Mode().Perm())

	require.NoError(t, os.Remove(confPath))
	require.NoError(t, Save())
	info, err = os.Stat(confPath)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())
}

func TestSaveDoesNotWriteThroughASymlink(t *testing.T) {
	confPath := useSettings(t, "")
	victim := filepath.Join(filepath.Dir(confPath), "victim")
	require.NoError(t, os.WriteFile(victim, []byte("untouched"), 0o600))
	require.NoError(t, os.Symlink(victim, confPath+".tmp"))
	Init(confPath)

	require.NoError(t, Save())
	assert.Equal(t, "untouched", readFile(t, victim))
}

// TestSaveRoundTripsAnyString saves values made of everything that means
// something to one of the formats. What is loaded must be what was saved, or
// the save must fail and leave the file alone; either way the keys next to it
// must not change.
func TestSaveRoundTripsAnyString(t *testing.T) {
	parts := []string{
		"a", "b", " ", "\n", "\r\n", "\t", `"`, `""`, `"""`, "'", "'''", "`", "#", ";", "=", ":", ",", `\`, `\"`, "$", "{",
		"[server]", "Host = 6.6.6.6", "host: 6.6.6.6", "%(JwtSecret)s", "%(Host)s", "%(none)s", "\uFEFF", "\u2028", "中",
	}
	rng := rand.New(rand.NewPCG(1, 2))
	values := []string{"x\"\"\"\nHost = 6.6.6.6\n[server]\nHost = 6.6.6.6\ny = \"\"\"", `C:\logs\`, "%(JwtSecret)s"}
	for range 400 {
		var value strings.Builder
		for range 1 + rng.IntN(7) {
			value.WriteString(parts[rng.IntN(len(parts))])
		}
		values = append(values, value.String())
	}

	confPath := useSettings(t, "")
	Init(confPath)
	AppSettings.JwtSecret = "jwt-secret"
	refused := 0
	for _, value := range values {
		DataBaseSettings.Host, DataBaseSettings.User, DataBaseSettings.Password = "db-host", "db-user", "db-secret"
		ServerSettings.Host = "server-host"
		AppSettings.JwtSecret = "jwt-secret"
		DataBaseSettings.User = value
		before := readFile(t, confPath)
		if err := Save(); err != nil {
			refused++
			require.Equal(t, before, readFile(t, confPath), "value %q", value)
			continue
		}

		*DataBaseSettings, ServerSettings.Host, AppSettings.JwtSecret = DataBase{}, "", ""
		Init(confPath)
		require.Equal(t, value, DataBaseSettings.User)
		require.Equal(t, "db-host", DataBaseSettings.Host, "value %q", value)
		require.Equal(t, "db-secret", DataBaseSettings.Password, "value %q", value)
		require.Equal(t, "server-host", ServerSettings.Host, "value %q", value)
		require.Equal(t, "jwt-secret", AppSettings.JwtSecret, "value %q", value)
	}
	t.Logf("%d of %d values refused", refused, len(values))
	assert.Less(t, refused, len(values)/4)
}

func TestReloadSaveAndProtectedFillAreSerialized(t *testing.T) {
	confPath := useSettings(t, testSection("database", [2]string{"Host", "file-host"}))
	Init(confPath)

	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for range 10 {
				assert.NoError(t, Reload())
				assert.NoError(t, Save())
				assert.NoError(t, ProtectedFill(DataBaseSettings, &DataBase{Host: "file-host"}))
			}
		})
	}
	wg.Wait()
	assert.Equal(t, "file-host", DataBaseSettings.Host)
}

// What was saved before must not come back from memory when the file no longer
// has it, or never had it, as with a json:"-" field of a nested struct.
func TestInitAfterSaveTakesNothingFromMemory(t *testing.T) {
	type nested struct {
		Secret string `json:"-"`
	}
	type custom struct {
		Name   string
		Nested nested
	}
	section := &custom{}
	Register("custom", section)
	t.Cleanup(func() { sections.Delete("custom") })

	confPath := useSettings(t, "")
	Init(confPath)
	*section = custom{Name: "saved", Nested: nested{Secret: "saved"}}
	require.NoError(t, Save())

	*section = custom{}
	require.NoError(t, os.WriteFile(confPath, nil, 0o600))
	Init(confPath)
	assert.Equal(t, custom{}, *section)
}

// Restoring a value from the environment after a save without it does not make
// it one that belongs in the file.
func TestSaveLeavesOutARestoredValueFromTheEnvironment(t *testing.T) {
	confPath := useSettings(t, "")
	t.Setenv("DATABASE_PASSWORD", "env-secret")
	Init(confPath)

	DataBaseSettings.Password = ""
	require.NoError(t, Save())
	DataBaseSettings.Password = "env-secret"
	require.NoError(t, Save())
	assert.NotContains(t, readFile(t, confPath), "env-secret")
}
