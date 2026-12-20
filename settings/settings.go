package settings

import (
	"log"
	"reflect"
	"sync"

	"github.com/elliotchance/orderedmap/v3"
)

var ConfPath string

// settingsMu serializes everything that replaces settings as a whole: Init,
// Reload, Save and ProtectedFill. Reading or setting a single field does not
// take it.
var settingsMu sync.Mutex

var sections = orderedmap.NewOrderedMap[string, any]()

func init() {
	sections.Set("app", AppSettings)
	sections.Set("server", ServerSettings)
	sections.Set("database", DataBaseSettings)
	sections.Set("redis", RedisSettings)
	sections.Set("sonyflake", SonyflakeSettings)
	sections.Set("log", LogSettings)
	sections.Set("sls", SLSSettings)
	sections.Set("log_intake", LogIntakeSettings)
}

// Register the setting, this should be called before Init
func Register(name string, ptr any) {
	sections.Set(name, ptr)
}

// WithoutRedis remove the redis settings
func WithoutRedis() {
	sections.Delete("redis")
}

// WithoutSonyflake remove the sonyflake settings
func WithoutSonyflake() {
	sections.Delete("sonyflake")
}

// Init the settings
func Init(confPath string) {
	settingsMu.Lock()
	defer settingsMu.Unlock()

	ConfPath = confPath
	if err := load(); err != nil {
		log.Fatalf("setting.init, fail to load %s: %v", confPath, err)
	}
}

// load fills the sections from the file and then from the environment.
func load() error {
	revertEnv()
	// A file that cannot be read must not cost the running process what the
	// environment gave it.
	err := readConf()
	if envErr := applyEnv(); err == nil {
		err = envErr
	}
	// To gin an empty mode means debug.
	if ServerSettings.RunMode == "" {
		ServerSettings.RunMode = DefaultRunMode
	}
	return err
}

// Save writes the settings to the config file. A value that came from the
// environment stays out of it: the file keeps what it had for that field.
func Save() (err error) {
	settingsMu.Lock()
	defer settingsMu.Unlock()

	values := orderedmap.NewOrderedMap[string, any]()
	for name, ptr := range sections.AllFromFront() {
		values.Set(name, withoutEnv(ptr))
	}
	if err = writeConf(values); err != nil {
		return
	}

	for name, ptr := range sections.AllFromFront() {
		if snapshot, ok := envSnapshots[ptr]; ok {
			value, _ := values.Get(name)
			snapshot.file = reflect.ValueOf(value).Elem()
		}
	}
	return
}
