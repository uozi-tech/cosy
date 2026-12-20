//go:build toml_settings || yaml_settings || json_settings

package settings

import (
	"bytes"
	"fmt"
	"os"
	"reflect"

	"github.com/elliotchance/orderedmap/v3"
)

// readConf reads the file into the sections
func readConf() error {
	data, err := os.ReadFile(ConfPath)
	if err != nil {
		return err
	}
	return decode(data, sections)
}

// Reload the settings
func Reload() error {
	settingsMu.Lock()
	defer settingsMu.Unlock()

	return load()
}

// MapTo the settings (kept for backward compatibility)
func MapTo(section string, v any) error {
	return nil
}

// ReflectFrom the settings (kept for backward compatibility)
func ReflectFrom(section string, v any) error {
	return nil
}

// writeConf writes the sections to the file
func writeConf(values *orderedmap.OrderedMap[string, any]) error {
	for name, ptr := range values.AllFromFront() {
		if err := checkSection(name, ptr); err != nil {
			return err
		}
	}
	data, err := encode(values)
	if err != nil {
		return err
	}
	return writeAtomically(ConfPath, data)
}

// checkSection returns an error unless the section reads back as it is. The
// encoders do not manage that for every string, and the next start would fail
// on a file that cannot be read.
func checkSection(name string, ptr any) error {
	section := orderedmap.NewOrderedMap[string, any]()
	section.Set(name, ptr)
	data, err := encode(section)
	if err != nil {
		return fmt.Errorf("section %s: %w", name, err)
	}

	section.Set(name, reflect.New(reflect.TypeOf(ptr).Elem()).Interface())
	if err = decode(data, section); err == nil {
		var again []byte
		if again, err = encode(section); err == nil && bytes.Equal(again, data) {
			return nil
		}
	}
	// A decoder error may quote the value, which may be a secret.
	return fmt.Errorf("settings: a value in section %s cannot be written to the file, "+
		"it would be read back as something else", name)
}
