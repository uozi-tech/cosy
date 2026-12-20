package model

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/go-gormigrate/gormigrate/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

// Init ends the process when it fails, so it runs in one of its own.
func TestInitStopsAtAFailedMigration(t *testing.T) {
	if failure := os.Getenv("COSY_TEST_MIGRATION"); failure != "" {
		results := map[string]error{
			"error":   errors.New("broken"),
			"warning": fmt.Errorf("migration: %w", &WarringError{Message: "broken"}),
		}
		if os.Getenv("COSY_TEST_CONTINUE") != "" {
			ContinueOnMigrationWarning(true)
		}
		step := func(id string, err error) *gormigrate.Migration {
			return &gormigrate.Migration{ID: id, Migrate: func(*gorm.DB) error {
				fmt.Println("ran", id)
				return err
			}}
		}
		RegisterMigrationsBeforeAutoMigrate([]*gormigrate.Migration{step("1", nil), step("2", results[failure]), step("3", nil)})
		RegisterMigration([]*gormigrate.Migration{step("4", nil)})
		Init(sqlite.Open("file::memory:?cache=shared"))
		fmt.Println("started")
		return
	}

	for _, tt := range []struct {
		failure, proceed string
		starts           bool
	}{
		{"none", "", true},
		{"error", "", false},
		{"error", "1", false},
		{"warning", "", false},
		{"warning", "1", true},
	} {
		t.Run(tt.failure+tt.proceed, func(t *testing.T) {
			command := exec.Command(os.Args[0], "-test.run=^TestInitStopsAtAFailedMigration$", "-test.v")
			command.Env = append(os.Environ(), "COSY_TEST_MIGRATION="+tt.failure, "COSY_TEST_CONTINUE="+tt.proceed)
			raw, err := command.CombinedOutput()
			output := string(raw)
			assert.Contains(t, output, "ran 2")
			assert.Equal(t, tt.failure == "none", strings.Contains(output, "ran 3"), output)
			if tt.starts {
				require.NoError(t, err, output)
				assert.Contains(t, output, "ran 4")
				assert.Contains(t, output, "started")
				return
			}
			var exit *exec.ExitError
			require.ErrorAs(t, err, &exit, output)
			assert.NotContains(t, output, "ran 4")
			assert.NotContains(t, output, "started")
			assert.Contains(t, output, "broken")
		})
	}
}

func TestWarringErrorIsWarningError(t *testing.T) {
	var err error = &WarringError{Message: "text"}
	warning, ok := errors.AsType[*WarningError](err)
	require.True(t, ok)
	assert.Equal(t, "text", warning.Error())
}
