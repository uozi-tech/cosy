package settings

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
)

// ProtectedFill copies the fields of newSettings to the fields of the same name
// in targetSettings; both are pointers to structs, of the same type or not. A
// target field tagged protected:"true" is left alone, also inside of nested
// structs. If a field cannot be copied, it returns an error and has not changed
// anything.
func ProtectedFill(targetSettings any, newSettings any) error {
	settingsMu.Lock()
	defer settingsMu.Unlock()

	target, source := reflect.ValueOf(targetSettings), reflect.ValueOf(newSettings)
	for target.Kind() == reflect.Pointer {
		target = target.Elem()
	}
	for source.Kind() == reflect.Pointer {
		source = source.Elem()
	}
	if !target.CanSet() || target.Kind() != reflect.Struct || source.Kind() != reflect.Struct {
		return errors.New("settings.ProtectedFill: both arguments must be pointers to structs")
	}

	var fill fillPlan
	if err := fill.addFields(target, source, ""); err != nil {
		return fmt.Errorf("settings.ProtectedFill: %w", err)
	}
	for _, set := range fill {
		set()
	}
	return nil
}

// fillPlan holds the assignments of a ProtectedFill until all are known to work.
type fillPlan []func()

func (p *fillPlan) addFields(target, source reflect.Value, path string) error {
	for i := range target.NumField() {
		field := target.Type().Field(i)
		sourceField, ok := source.Type().FieldByName(field.Name)
		if !ok || len(sourceField.Index) > 1 || !field.IsExported() || field.Tag.Get("protected") == "true" {
			continue
		}
		fieldPath := strings.TrimPrefix(path+"."+field.Name, ".")
		if err := p.add(target.Field(i), source.FieldByIndex(sourceField.Index), fieldPath); err != nil {
			return err
		}
	}
	return nil
}

func (p *fillPlan) add(target, source reflect.Value, path string) error {
	sameType := source.Type().AssignableTo(target.Type())
	switch {
	case sameType && !hasProtected(target.Type(), map[reflect.Type]bool{}):
		*p = append(*p, func() { target.Set(source) })
		return nil

	case target.Kind() == reflect.Struct && source.Kind() == reflect.Struct:
		return p.addFields(target, source, path)

	case !sameType:
		return fmt.Errorf("%s: cannot assign %s to %s", path, source.Type(), target.Type())

	case target.Kind() != reflect.Pointer:
		return fmt.Errorf("%s: the protected fields inside of %s cannot be matched to the new ones", path, target.Type())

	case source.IsNil():
		return nil // a nil pointer would take the protected fields with it

	case target.IsNil():
		created := reflect.New(target.Type().Elem())
		*p = append(*p, func() { target.Set(created) })
		return p.add(created.Elem(), source.Elem(), path)

	default:
		return p.add(target.Elem(), source.Elem(), path)
	}
}

// hasProtected reports whether a value of type t can hold a protected field.
func hasProtected(t reflect.Type, seen map[reflect.Type]bool) bool {
	switch t.Kind() {
	case reflect.Pointer, reflect.Slice, reflect.Array, reflect.Map:
		return hasProtected(t.Elem(), seen)
	case reflect.Struct:
		if seen[t] {
			return false
		}
		seen[t] = true
		for i := range t.NumField() {
			if field := t.Field(i); field.Tag.Get("protected") == "true" || hasProtected(field.Type, seen) {
				return true
			}
		}
	}
	return false
}
