package sandbox

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/uozi-tech/cosy/settings"
)

func TestCheckDatabase(t *testing.T) {
	for _, tt := range []struct {
		host, name string
		allowed    bool
	}{
		// a local database may have any name
		{"127.0.0.1", "trade", true},
		{"localhost", "production", true},
		{"LOCALHOST", "shop", true},
		{"db.localhost", "shop", true},
		{"::1", "shop", true},
		{"[::1]", "shop", true},
		{"0.0.0.0", "shop", true},
		{"", "shop", true},
		{"/var/run/postgresql", "shop", true},
		// so may one in a container next to the tests
		{"mysql", "shop", true},
		{"host.docker.internal", "shop", true},
		// anywhere else it has to be named as one for tests
		{"db.example.com", "shop", false},
		{"rm-abc.mysql.rds.aliyuncs.com", "shop_prod", false},
		{"192.168.1.10", "shop", false},
		{"10.0.0.5", "contest", false},
		{"10.0.0.5", "latest", false},
		{"2001:db8::1", "shop", false},
		{"db1.example.com,db2.example.com", "shop", false},
		{"db.example.com", "shop_test", true},
		{"db.example.com", "Test-Shop", true},
		{"db.example.com", "testing", true},
	} {
		for _, databaseType := range []string{"mysql", "pgsql"} {
			err := checkDatabase(databaseType, &settings.DataBase{Host: tt.host, Name: tt.name})
			assert.Equal(t, tt.allowed, err == nil, "%s on %s", tt.name, tt.host)
		}
	}

	remote := &settings.DataBase{Host: "db.example.com", Name: "shop"}
	assert.NoError(t, checkDatabase("", remote), "no database is used")
	assert.NoError(t, checkDatabase("sqlite", remote), "SQLite is a local file")
}

func TestRunRefusesProductionDatabase(t *testing.T) {
	previous := *settings.DataBaseSettings
	t.Cleanup(func() { *settings.DataBaseSettings = previous })
	config := filepath.Join(t.TempDir(), "app.ini")
	content := "[database]\nHost = db.example.invalid\nName = shop\n"
	require.NoError(t, os.WriteFile(config, []byte(content), 0o600))

	assert.Panics(t, func() {
		NewInstance(config, "pgsql").RegisterModels(Note{}).Run(func(*Instance) {
			t.Error("the test must not run")
		})
	})

	t.Cleanup(func() { *Settings = Config{} })
	require.NoError(t, os.WriteFile(config, []byte(content+"[cosy_sandbox]\nAllowRemoteDatabase = true\n"), 0o600))
	settings.Init(config)
	assert.NoError(t, checkDatabase("pgsql", settings.DataBaseSettings))
}
