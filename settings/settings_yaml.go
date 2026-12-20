//go:build yaml_settings && !toml_settings && !json_settings

package settings

import (
	"log"
	"os"
	"reflect"

	"github.com/elliotchance/orderedmap/v3"
	"go.yaml.in/yaml/v4"
)

var (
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
	data, err := os.ReadFile(ConfPath)
	if err != nil {
		return err
	}

	tmpConfig := make(map[string]any)
	err = yaml.Unmarshal(data, &tmpConfig)
	if err != nil {
		return err
	}

	for name, sectionData := range tmpConfig {
		ptr, ok := sections.Get(name)
		if ok {
			bytes, err := yaml.Marshal(sectionData)
			if err != nil {
				return err
			}

			err = yaml.Unmarshal(bytes, ptr)
			if err != nil {
				return err
			}
		}
	}

	return nil
}

// Reload the settings
func Reload() error {
	return load()
}

// Set up the settings
func setup() {
	err := load()
	if err != nil {
		log.Fatalf("setting.init, fail to parse YAML file: %v", err)
	}
}

// MapTo the settings (kept for backward compatibility)
func MapTo(section string, v any) error {
	return nil
}

// ReflectFrom the settings (kept for backward compatibility)
func ReflectFrom(section string, v any) {
}

// ProtectedFill fill the target settings with new settings
func ProtectedFill(targetSettings any, newSettings any) {
	settingsMu.Lock()
	defer settingsMu.Unlock()

	s := reflect.TypeOf(targetSettings).Elem()
	vt := reflect.ValueOf(targetSettings).Elem()
	vn := reflect.ValueOf(newSettings).Elem()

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

	configToSave := make(map[string]any)

	for name, ptr := range sections.AllFromFront() {
		configToSave[name] = ptr
	}

	return writeAtomically(ConfPath, func(f *os.File) error {
		// Same layout as files written with yaml v3. NewEncoder would wrap long strings at 80 columns.
		dumper, err := yaml.NewDumper(f, yaml.WithV3Defaults(), yaml.WithIndent(2), yaml.WithLineWidth(-1))
		if err != nil {
			return err
		}

		if err := dumper.Dump(configToSave); err != nil {
			_ = dumper.Close()
			return err
		}

		return dumper.Close()
	})
}

// WithoutRedis remove the redis settings
func WithoutRedis() {
	sections.Delete("redis")
}

// WithoutSonyflake remove the sonyflake settings
func WithoutSonyflake() {
	sections.Delete("sonyflake")
}
