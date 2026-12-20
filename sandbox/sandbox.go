package sandbox

import (
	"context"
	"strings"
	"sync"
	"uuid"

	"github.com/gin-gonic/gin"
	"github.com/go-gormigrate/gormigrate/v2"
	goredis "github.com/redis/go-redis/v9"
	mysql "github.com/uozi-tech/cosy-driver-mysql"
	postgres "github.com/uozi-tech/cosy-driver-postgres"
	sqlite "github.com/uozi-tech/cosy-driver-sqlite"
	"github.com/uozi-tech/cosy/cron"
	"github.com/uozi-tech/cosy/kernel"
	"github.com/uozi-tech/cosy/logger"
	"github.com/uozi-tech/cosy/model"
	"github.com/uozi-tech/cosy/redis"
	"github.com/uozi-tech/cosy/router"
	"github.com/uozi-tech/cosy/settings"
	"github.com/uozi-tech/cosy/sonyflake"
	"gorm.io/gorm"
)

// mutex is held from the setup to the end of the cleanup of an instance: both
// work on package-level state such as the settings and the database.
var mutex sync.Mutex

type Instance struct {
	// scope is the prefix of every table and Redis key of the instance
	scope    string
	confPath string

	// databaseType
	// is the type of database, currently support mysql, pgsql, sqlite
	databaseType string

	models []any
	client *Client
	ctx    context.Context

	// What setUp opened, nil if it did not. The cleanup must not go by the
	// settings or the global instances, which the test may have changed.
	cancel context.CancelFunc
	db     *gorm.DB
	redis  *goredis.Client
	// migrationTable is the original gormigrate.DefaultOptions.TableName
	migrationTable string
}

func NewInstance(configPath, databaseType string) *Instance {
	return &Instance{
		scope:        uuid.New().String(),
		confPath:     configPath,
		databaseType: databaseType,
		client:       newClient(),
		ctx:          context.Background(),
	}
}

// RegisterModels registers the models to create tables for when Run starts
func (t *Instance) RegisterModels(models ...any) *Instance {
	t.models = append(t.models, models...)
	return t
}

// Run calls f with a database and Redis prefix of its own and cleans both up
// afterwards. Instances that run at the same time take turns.
//
// It panics if the configured database may be in production use, see Settings.
func (t *Instance) Run(f func(*Instance)) {
	mutex.Lock()
	defer mutex.Unlock()
	defer logger.Sync()
	defer t.cleanUp()

	t.setUp()
	f(t)
}

func (t *Instance) setUp() {
	t.ctx, t.cancel = context.WithCancel(context.Background())

	// The table that records the migrations does not get the table prefix
	t.migrationTable = gormigrate.DefaultOptions.TableName
	gormigrate.DefaultOptions.TableName = t.scope + t.migrationTable

	model.RegisterModels(t.models...)

	// Initialize settings package
	settings.Init(t.confPath)

	if err := checkDatabase(t.databaseType, settings.DataBaseSettings); err != nil {
		panic(err)
	}

	// Set gin mode
	gin.SetMode(settings.ServerSettings.RunMode)

	// Initialize logger package
	logger.Init(settings.ServerSettings.RunMode)

	settings.DataBaseSettings.TablePrefix = t.scope

	// If redis settings addr is not empty, init redis
	if settings.RedisSettings.Addr != "" {
		settings.RedisSettings.Prefix = t.scope
		redis.Init()
		t.redis = redis.GetClient()
	}

	// Initialize sonyflake
	sonyflake.Init()

	// Start cron
	cron.Start()

	// Kernel boot
	kernel.Boot(t.ctx)

	// Connect to database
	switch t.databaseType {
	case "mysql":
		t.db = model.Init(mysql.Open(settings.DataBaseSettings))
	case "pgsql":
		t.db = model.Init(postgres.Open(settings.DataBaseSettings))
	case "sqlite":
		t.db = model.Init(sqlite.Open("", settings.DataBaseSettings))
	}
	t.warnFixedTableNames()

	// Initialize router
	if err := router.Init(); err != nil {
		logger.Fatal(err)
	}
}

// warnFixedTableNames reports the models the table prefix has no effect on,
// because they have a TableName method.
func (t *Instance) warnFixedTableNames() {
	if t.db == nil {
		return
	}
	for _, m := range model.GenerateAllModel() {
		stmt := &gorm.Statement{DB: t.db}
		if err := stmt.Parse(m); err == nil && !strings.HasPrefix(stmt.Schema.Table, t.scope) {
			logger.Warnf("sandbox: %T always uses the table %s, which is shared with everything else in the database and not cleaned up",
				m, stmt.Schema.Table)
		}
	}
}

func (t *Instance) cleanUp() {
	// Stop the background work first, it would go on with the database and the
	// prefix of the next instance
	t.cancel()
	cron.Stop()

	gormigrate.DefaultOptions.TableName = t.migrationTable
	if t.databaseType != "" {
		model.ClearCollection()
	}
	if t.db != nil {
		t.dropTables()
	}
	if t.redis != nil {
		t.deleteKeys()
	}
}

func (t *Instance) dropTables() {
	migrator := t.db.Migrator()
	tables, err := migrator.GetTables()
	if err != nil {
		logger.Errorf("sandbox: failed to list the tables: %v", err)
	}
	for _, table := range tables {
		if !strings.HasPrefix(table, t.scope) {
			continue
		}
		if err := migrator.DropTable(table); err != nil {
			logger.Errorf("sandbox: failed to drop table %s: %v", table, err)
		}
	}
}

func (t *Instance) deleteKeys() {
	ctx := context.Background()
	iter := t.redis.Scan(ctx, 0, t.scope+":*", 1000).Iterator()
	for iter.Next(ctx) {
		if err := t.redis.Del(ctx, iter.Val()).Err(); err != nil {
			logger.Errorf("sandbox: failed to delete redis key %s: %v", iter.Val(), err)
		}
	}
	if err := iter.Err(); err != nil {
		logger.Errorf("sandbox: failed to list the redis keys: %v", err)
	}
}

func (t *Instance) GetClient() *Client {
	return t.client
}

func (t *Instance) Context() context.Context {
	return t.ctx
}
