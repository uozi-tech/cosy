//go:build !toml_settings && !yaml_settings && !json_settings

package settings

import (
	"bytes"
	"cmp"
	"crypto/rand"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/elliotchance/orderedmap/v3"
	"gopkg.in/ini.v1"
)

var Conf *ini.File

var iniOptions = ini.LoadOptions{
	Loose:                 true,
	AllowShadows:          true,
	EscapeSliceDelimiters: true,
}

// loadConf reads the file into Conf
func loadConf() error {
	conf, err := ini.LoadSources(iniOptions, ConfPath)
	if err != nil {
		return err
	}
	Conf = conf
	return nil
}

// readConf reads the file into Conf and the sections
func readConf() error {
	if err := loadConf(); err != nil {
		return err
	}
	for name, ptr := range sections.AllFromFront() {
		if err := Conf.Section(name).MapTo(ptr); err != nil {
			return fmt.Errorf("section %s: %w", name, err)
		}
	}
	return nil
}

// Reload reads the file into Conf again. It does not change the registered
// structs, use MapTo to update one.
func Reload() error {
	settingsMu.Lock()
	defer settingsMu.Unlock()

	return loadConf()
}

// MapTo the settings
func MapTo(section string, v any) error {
	settingsMu.Lock()
	defer settingsMu.Unlock()

	return Conf.Section(section).MapTo(v)
}

// ReflectFrom the settings
func ReflectFrom(section string, v any) error {
	settingsMu.Lock()
	defer settingsMu.Unlock()

	return Conf.Section(section).ReflectFrom(v)
}

// writeConf writes what Conf holds, with the sections in place of what it has
// for them. Conf itself only changes once the file has.
func writeConf(values *orderedmap.OrderedMap[string, any]) error {
	conf := ini.Empty(iniOptions)
	for _, section := range Conf.Sections() {
		target := conf.Section(section.Name())
		target.Comment, target.TrailingComment = section.Comment, section.TrailingComment
		if err := replaceKeys(target, section.Keys()); err != nil {
			return err
		}
	}

	var changed []*ini.Section
	for name, ptr := range values.AllFromFront() {
		// A file of its own, because in a shared one a key missing in section
		// "a.b" is looked up in "a", and would be overwritten there.
		file := ini.Empty(iniOptions)
		if err := file.Section(name).ReflectFrom(ptr); err != nil {
			return fmt.Errorf("section %s: %w", name, err)
		}
		changed = append(changed, file.Sections()...)
	}
	for _, section := range changed {
		for _, key := range section.Keys() {
			alone := ini.Empty(iniOptions)
			if err := replaceKeys(alone.Section(""), []*ini.Key{key}); err != nil {
				return err
			}
			if _, _, err := encodeINI(alone); err != nil {
				return fmt.Errorf("%s in section %s: %w", key.Name(), section.Name(), err)
			}
		}
		if err := replaceKeys(conf.Section(section.Name()), section.Keys()); err != nil {
			return err
		}
	}

	data, written, err := encodeINI(conf)
	if err != nil {
		return err
	}
	for _, section := range changed {
		for _, key := range section.Keys() {
			// String replaces %(name)s by the value of the key of that name,
			// which would tell whoever set this value what the other one is.
			if written.Section(section.Name()).Key(key.Name()).String() != key.Value() {
				return fmt.Errorf("%s in section %s: %w", key.Name(), section.Name(), errNotINI)
			}
		}
	}

	if err = writeAtomically(ConfPath, data); err != nil {
		return err
	}
	return loadConf()
}

// replaceKeys sets keys in section. Key.SetValue would not do: a key that the
// file has twice keeps its second value then.
func replaceKeys(section *ini.Section, keys []*ini.Key) error {
	for _, key := range keys {
		if !slices.Contains(section.KeyStrings(), key.Name()) {
			if _, err := section.NewKey(key.Name(), ""); err != nil {
				return err
			}
		}
		target := section.Key(key.Name())
		comment := cmp.Or(target.Comment, key.Comment)
		*target = *key
		target.Comment = comment
	}
	return nil
}

var errNotINI = errors.New("settings: the value cannot be written to an INI file, it would be read back as something else")

// encodeINI returns file as text, and the text read back. INI has no escapes,
// so there are values it cannot hold, and one that ends too early would let the
// rest of it set other keys: it is an error if the text is not what file is.
func encodeINI(file *ini.File) ([]byte, *ini.File, error) {
	data, err := formatINI(file)
	if err != nil {
		return nil, nil, err
	}
	// The parser quotes the line it stopped at, which may be part of a secret.
	written, err := ini.LoadSources(iniOptions, data)
	if err != nil || !sameINI(written, file) {
		return nil, nil, errNotINI
	}
	return data, written, nil
}

func sameINI(a, b *ini.File) bool {
	return slices.EqualFunc(a.Sections(), b.Sections(), func(a, b *ini.Section) bool {
		return a.Name() == b.Name() && slices.EqualFunc(a.Keys(), b.Keys(), func(a, b *ini.Key) bool {
			return a.Name() == b.Name() && slices.Equal(a.ValueWithShadows(), b.ValueWithShadows())
		})
	})
}

// formatINI lets the ini package write file, except for two kinds of values
// that it does not quote in a way it can read: a value ending in a backslash is
// written bare and takes the next line with it, and one of several lines is put
// between """ even if it contains that. Both are fine between backquotes.
func formatINI(file *ini.File) ([]byte, error) {
	var quoted []string
	for _, section := range file.Sections() {
		for _, key := range section.Keys() {
			value := key.Value()
			broken := strings.HasSuffix(value, `\`) || strings.Contains(value, "\n") && strings.Contains(value, `"""`)
			if !broken || strings.Contains(value, "`") || len(key.ValueWithShadows()) > 1 {
				continue
			}

			placeholder, err := ini.Empty(iniOptions).Section("").NewKey(key.Name(), rand.Text())
			if err != nil {
				return nil, err
			}
			quoted = append(quoted, placeholder.Value(), "`"+value+"`")
			original := *key
			defer func() { *key = original }()
			*key = *placeholder
			key.Comment = original.Comment
		}
	}

	var buf bytes.Buffer
	if _, err := file.WriteTo(&buf); err != nil {
		return nil, err
	}
	return []byte(strings.NewReplacer(quoted...).Replace(buf.String())), nil
}
