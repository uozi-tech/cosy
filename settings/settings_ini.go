//go:build !toml_settings && !yaml_settings && !json_settings

package settings

import (
	"log"
	"os"
	"reflect"

	"github.com/elliotchance/orderedmap/v3"
	"gopkg.in/ini.v1"
)

var (
	Conf     *ini.File
	ConfPath string
)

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

// Init the settings
func Init(confPath string) {
	ConfPath = confPath
	setup()
	parseAllEnv()
}

// Load the settings
func load() (err error) {
	Conf, err = ini.LoadSources(ini.LoadOptions{
		Loose:        true,
		AllowShadows: true,
	}, ConfPath)

	return
}

// Reload the settings
func Reload() error {
	return load()
}

// Set up the settings
func setup() {
	err := load()
	if err != nil {
		log.Fatalf("setting.init, fail to parse 'app.ini': %v", err)
	}
	for name, ptr := range sections.AllFromFront() {
		err = MapTo(name, ptr)
		if err != nil {
			log.Fatalf("setting.MapTo %s err: %v", name, err)
		}
	}
}

// MapTo the settings
func MapTo(section string, v any) error {
	return Conf.Section(section).MapTo(v)
}

// ReflectFrom the settings
func ReflectFrom(section string, v any) {
	err := Conf.Section(section).ReflectFrom(v)
	if err != nil {
		log.Fatalf("Cfg.ReflectFrom %s err: %v", section, err)
	}
}

// ProtectedFill fill the target settings with new settings
func ProtectedFill(targetSettings any, newSettings any) {
	settingsMu.Lock()
	defer settingsMu.Unlock()

	s := reflect.TypeOf(targetSettings).Elem()
	vt := reflect.ValueOf(targetSettings).Elem()
	vn := reflect.ValueOf(newSettings).Elem()

	// copy the values from new to target settings if it is not protected
	for i := 0; i < s.NumField(); i++ {
		if s.Field(i).Tag.Get("protected") != "true" {
			vt.Field(i).Set(vn.Field(i))
		}
	}
}

// Save the settings
func Save() (err error) {
	settingsMu.Lock()
	defer settingsMu.Unlock()

	for name, ptr := range sections.AllFromFront() {
		ReflectFrom(name, ptr)
	}

	err = writeAtomically(ConfPath, func(f *os.File) error {
		_, err := Conf.WriteTo(f)
		return err
	})
	if err != nil {
		return
	}
	setup()
	return
}

// WithoutRedis remove the redis settings
func WithoutRedis() {
	sections.Delete("redis")
}

// WithoutSonyflake remove the sonyflake settings
func WithoutSonyflake() {
	sections.Delete("sonyflake")
}
