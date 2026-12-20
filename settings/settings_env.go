package settings

import (
	"fmt"
	"log"
	"os"
	"reflect"
	"strings"

	"github.com/caarlos0/env/v11"
)

var envPrefix = ""

func SetEnvPrefix(prefix string) {
	envPrefix = prefix
}

// envSnapshot is a section as the file left it, and as the environment left it
// after that. A field that still has its env value came from the environment.
type envSnapshot struct {
	file, env reflect.Value
}

// envSnapshots has a snapshot of every section struct, by its pointer.
var envSnapshots = map[any]*envSnapshot{}

func parseEnv(ptr any, prefix string) error {
	options := env.Options{
		Environment:           env.ToMap(os.Environ()),
		Prefix:                envPrefix + prefix,
		UseFieldNameByDefault: true,
	}

	fields, err := env.GetFieldParamsWithOptions(ptr, options)
	if err != nil {
		return err
	}
	for _, field := range fields {
		if value := options.Environment[field.Key]; isServiceLink(field.Key, value) {
			log.Printf("settings: ignoring %s=%s, Kubernetes sets it for a Service of that name; "+
				"use settings.SetEnvPrefix to keep the names apart\n", field.Key, value)
			delete(options.Environment, field.Key)
		}
	}

	return env.ParseWithOptions(ptr, options)
}

// isServiceLink reports whether Kubernetes set the variable: every container
// gets <NAME>_PORT=tcp://<ip>:<port> for each Service in its namespace.
func isServiceLink(key, value string) bool {
	if !strings.HasSuffix(key, "_PORT") {
		return false
	}
	protocol, _, found := strings.Cut(value, "://")
	return found && (protocol == "tcp" || protocol == "udp" || protocol == "sctp")
}

// applyEnv sets the fields the environment has a value for.
func applyEnv() error {
	for name, ptr := range sections.AllFromFront() {
		section := reflect.ValueOf(ptr)
		if section.Kind() == reflect.Pointer && section.Elem().Kind() == reflect.Map {
			continue // no fields to name a variable after
		}

		file := cloneValue(section)
		if err := parseEnv(ptr, strings.ToUpper(name)+"_"); err != nil {
			return fmt.Errorf("settings.parseEnv: section %s: %w", name, err)
		}
		envSnapshots[ptr] = &envSnapshot{file: file.Elem(), env: cloneValue(section).Elem()}
	}
	return nil
}

// revertEnv undoes applyEnv for every field that has not been changed since.
func revertEnv() {
	for ptr, snapshot := range envSnapshots {
		revertValue(reflect.ValueOf(ptr).Elem(), snapshot.file, snapshot.env)
	}
	clear(envSnapshots)
}

// withoutEnv returns a copy of the section ptr points to for which applyEnv has
// been undone, or ptr itself if the environment never touched the section.
func withoutEnv(ptr any) any {
	section := reflect.ValueOf(ptr)
	if section.Kind() != reflect.Pointer || envSnapshots[ptr] == nil {
		return ptr
	}
	section = cloneValue(section)
	revertValue(section.Elem(), envSnapshots[ptr].file, envSnapshots[ptr].env)
	return section.Interface()
}

func revertValue(value, file, env reflect.Value) {
	eachSetting(value, file, env, func(value, file, env reflect.Value) {
		if reflect.DeepEqual(value.Interface(), env.Interface()) {
			value.Set(file)
		}
	})
}

// saved takes over what the file has after a save, for the fields that the
// environment set. The others stay equal on both sides, so that there is nothing
// to undo: they are the application's, whatever value they have.
func (s *envSnapshot) saved(written reflect.Value) {
	eachSetting(s.file, s.env, written, func(file, env, written reflect.Value) {
		if !reflect.DeepEqual(file.Interface(), env.Interface()) {
			file.Set(written)
		}
	})
}

// eachSetting calls visit for every field of three structs of the same type,
// also inside of nested structs.
func eachSetting(a, b, c reflect.Value, visit func(a, b, c reflect.Value)) {
	if hasSettableField(a) {
		for i := range a.NumField() {
			if a.Field(i).CanSet() {
				eachSetting(a.Field(i), b.Field(i), c.Field(i), visit)
			}
		}
		return
	}
	if a.Kind() == reflect.Pointer && !a.IsNil() && !b.IsNil() && !c.IsNil() {
		eachSetting(a.Elem(), b.Elem(), c.Elem(), visit)
		return
	}
	visit(a, b, c)
}

// hasSettableField tells a struct of settings from one that is a value of its
// own, such as time.Time.
func hasSettableField(value reflect.Value) bool {
	if value.Kind() != reflect.Struct {
		return false
	}
	for i := range value.NumField() {
		if value.Field(i).CanSet() {
			return true
		}
	}
	return false
}

// cloneValue copies value with everything it refers to, so that the copy keeps
// its content when the original is changed in place.
func cloneValue(value reflect.Value) reflect.Value {
	clone := reflect.New(value.Type()).Elem()
	clone.Set(value)
	switch value.Kind() {
	case reflect.Pointer:
		if !value.IsNil() {
			clone.Set(cloneValue(value.Elem()).Addr())
		}
	case reflect.Struct:
		for i := range value.NumField() {
			if clone.Field(i).CanSet() {
				clone.Field(i).Set(cloneValue(value.Field(i)))
			}
		}
	case reflect.Slice:
		if !value.IsNil() {
			clone.Set(reflect.MakeSlice(value.Type(), value.Len(), value.Len()))
			for i := range value.Len() {
				clone.Index(i).Set(cloneValue(value.Index(i)))
			}
		}
	case reflect.Map:
		if !value.IsNil() {
			clone.Set(reflect.MakeMapWithSize(value.Type(), value.Len()))
			for key, element := range value.Seq2() {
				clone.SetMapIndex(key, cloneValue(element))
			}
		}
	}
	return clone
}
