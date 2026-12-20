package sandbox

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-co-op/gocron/v2"
	"github.com/go-gormigrate/gormigrate/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/uozi-tech/cosy/cron"
	"github.com/uozi-tech/cosy/cuid2"
	"github.com/uozi-tech/cosy/kernel"
	"github.com/uozi-tech/cosy/model"
	"github.com/uozi-tech/cosy/redis"
	"github.com/uozi-tech/cosy/settings"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

type Note struct {
	model.Model
	Text string
}

// sqliteConfig writes a configuration for a SQLite database of its own, without
// Redis, and returns its path and that of the database.
func sqliteConfig(t *testing.T) (config, database string) {
	previous := *settings.RedisSettings
	*settings.RedisSettings = settings.RedisConfig{}
	t.Cleanup(func() { *settings.RedisSettings = previous })

	dir := t.TempDir()
	config = filepath.Join(dir, "app.ini")
	content := fmt.Sprintf("[server]\nRunMode = debug\n[database]\nName = %s\n", filepath.Join(dir, "cosy"))
	require.NoError(t, os.WriteFile(config, []byte(content), 0o600))
	return config, filepath.Join(dir, "cosy.db")
}

func tables(t *testing.T, db *gorm.DB) (names []string) {
	t.Helper()
	list, err := db.Migrator().GetTables()
	require.NoError(t, err)
	for _, name := range list {
		if !strings.HasPrefix(name, "sqlite_") { // internal, cannot be dropped
			names = append(names, name)
		}
	}
	return names
}

func withPrefix(names []string, prefix string) (matching []string) {
	for _, name := range names {
		if strings.HasPrefix(name, prefix) {
			matching = append(matching, name)
		}
	}
	return matching
}

// A test may change the settings, by reloading them for example. The cleanup
// has to go by the prefix of the instance all the same.
func TestCleanUpGoesByItsOwnPrefix(t *testing.T) {
	foreign := "keep_" + cuid2.Generate()
	var scope string

	NewInstance("../app.ini", "pgsql").RegisterModels(Note{}).Run(func(instance *Instance) {
		scope = instance.scope
		db := model.UseDB(instance.ctx)
		require.NoError(t, redis.Set("own", 1, time.Minute))
		require.NoError(t, db.Exec(fmt.Sprintf(`CREATE TABLE "%s_table" (id int)`, foreign)).Error)

		settings.DataBaseSettings.TablePrefix = foreign
		settings.RedisSettings.Prefix = foreign
		require.NoError(t, redis.Set("key", 1, time.Minute))
	})

	db := model.UseDB(t.Context())
	defer func() {
		assert.NoError(t, db.Exec(fmt.Sprintf(`DROP TABLE IF EXISTS "%s_table"`, foreign)).Error)
		assert.NoError(t, redis.GetClient().Del(t.Context(), foreign+":key").Err())
	}()

	assert.Equal(t, []string{foreign + "_table"}, withPrefix(tables(t, db), foreign))
	assert.Empty(t, withPrefix(tables(t, db), scope))
	assert.Equal(t, int64(1), redis.GetClient().Exists(t.Context(), foreign+":key").Val())
	assert.Equal(t, int64(0), redis.GetClient().Exists(t.Context(), scope+":own").Val())
}

// Instances used at the same time take turns, from the setup to the end of the
// cleanup, and each one gets its own models.
func TestParallelInstances(t *testing.T) {
	var (
		wg     sync.WaitGroup
		mu     sync.Mutex
		scopes []string
	)
	for range 5 {
		wg.Go(func() {
			NewInstance("../app.ini", "pgsql").RegisterModels(Note{}).Run(func(instance *Instance) {
				mu.Lock()
				scopes = append(scopes, instance.scope)
				mu.Unlock()
				assert.NoError(t, model.UseDB(instance.ctx).Create(&Note{Text: "x"}).Error)
				assert.NoError(t, redis.Set("key", 1, time.Minute))
			})
		})
	}
	wg.Wait()

	left := tables(t, model.UseDB(t.Context()))
	for _, scope := range scopes {
		assert.Empty(t, withPrefix(left, scope))
		assert.Equal(t, int64(0), redis.GetClient().Exists(t.Context(), scope+":key").Val())
	}
}

// Nothing is left in a SQLite database either, and its other tables are not
// touched. Without Redis there is nothing to clean up there.
func TestSQLiteWithoutRedis(t *testing.T) {
	config, database := sqliteConfig(t)
	existing, err := gorm.Open(sqlite.Open(database))
	require.NoError(t, err)
	require.NoError(t, existing.Exec("CREATE TABLE notes (id int)").Error)

	NewInstance(config, "sqlite").RegisterModels(Note{}).Run(func(instance *Instance) {
		db := model.UseDB(instance.ctx)
		assert.NoError(t, db.Create(&Note{Text: "x"}).Error)
		assert.Len(t, withPrefix(tables(t, db), instance.scope), 1)
	})

	assert.Equal(t, []string{"notes"}, tables(t, existing))
}

// The migrations that ran are recorded per instance. A shared table would keep
// them from running for the next one, and for the application that uses the
// same database.
func TestMigrationsAreRecordedPerInstance(t *testing.T) {
	// A migration cannot be unregistered, so keep it away from the other tests
	if os.Getenv("SANDBOX_TEST_MIGRATIONS") == "" {
		cmd := exec.Command(os.Args[0], "-test.run=^"+t.Name()+"$")
		cmd.Env = append(os.Environ(), "SANDBOX_TEST_MIGRATIONS=1")
		output, err := cmd.CombinedOutput()
		assert.NoError(t, err, "%s", output)
		return
	}

	config, database := sqliteConfig(t)
	var runs atomic.Int32
	model.RegisterMigration([]*gormigrate.Migration{{
		ID: "sandbox-test",
		Migrate: func(db *gorm.DB) error {
			runs.Add(1)
			return nil
		},
	}})

	for want := range int32(2) {
		NewInstance(config, "sqlite").RegisterModels(Note{}).Run(func(*Instance) {
			assert.Equal(t, want+1, runs.Load())
		})
	}

	db, err := gorm.Open(sqlite.Open(database))
	require.NoError(t, err)
	assert.Empty(t, tables(t, db))
	assert.Equal(t, "migrations", gormigrate.DefaultOptions.TableName)
}

// What runs in the background must not go on with the database of the next
// instance.
func TestBackgroundWorkStops(t *testing.T) {
	config, _ := sqliteConfig(t)
	t.Cleanup(kernel.ClearRegisteredGoroutines)

	stopped := make(chan struct{})
	kernel.RegisterGoroutine(func(ctx context.Context) {
		<-ctx.Done()
		close(stopped)
	})
	var ticks atomic.Int32
	cron.RegisterJob("sandbox-test", func(s gocron.Scheduler) {
		_, err := s.NewJob(gocron.DurationJob(20*time.Millisecond), gocron.NewTask(func() { ticks.Add(1) }))
		assert.NoError(t, err)
	})
	t.Cleanup(func() { cron.RegisterJob("sandbox-test", func(gocron.Scheduler) {}) })

	NewInstance(config, "sqlite").Run(func(*Instance) {
		assert.Eventually(t, func() bool { return ticks.Load() > 0 }, 3*time.Second, 5*time.Millisecond)
	})

	select {
	case <-stopped:
	case <-time.After(3 * time.Second):
		t.Error("the goroutine is still running")
	}
	after := ticks.Load()
	time.Sleep(100 * time.Millisecond)
	assert.Equal(t, after, ticks.Load(), "the cron job is still running")
}

// The cleanup also runs, and the next instance gets its turn, when the test
// does not get to its end.
func TestCleanUpAfterPanic(t *testing.T) {
	config, database := sqliteConfig(t)
	assert.PanicsWithValue(t, "test failed", func() {
		NewInstance(config, "sqlite").RegisterModels(Note{}).Run(func(*Instance) { panic("test failed") })
	})

	db, err := gorm.Open(sqlite.Open(database))
	require.NoError(t, err)
	assert.Empty(t, tables(t, db))
	NewInstance(config, "sqlite").Run(func(*Instance) {})
}
