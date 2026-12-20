package structcodec

import (
	"database/sql/driver"
	"math"
	"reflect"
	"strings"

	"github.com/guregu/null/v6"
)

// Fields tells which type of field Decode fills from a key. The zero value
// knows no field.
type Fields struct {
	plan    *decodePlan
	element reflect.Type
}

// FieldsOf returns the fields of a struct type, or of the elements of a list
// or pointer type. Every key of a map type has the type of its elements.
func FieldsOf(typ reflect.Type) Fields {
	for typ != nil && registeredConverter(typ) == nil && builtinSpecialDecoder(typ) == nil {
		switch typ.Kind() {
		case reflect.Pointer, reflect.Slice, reflect.Array:
			typ = typ.Elem()
			continue
		case reflect.Map:
			return Fields{element: typ.Elem()}
		case reflect.Struct:
			if plan, err := getPlan(typ); err == nil {
				return Fields{plan: plan}
			}
		}
		break
	}
	return Fields{}
}

// Type returns the type of the field for key, matched as Decode does, or nil.
func (fields Fields) Type(key string) reflect.Type {
	if fields.plan == nil {
		return fields.element
	}
	if index, ok := fields.plan.index[key]; ok {
		return fields.plan.fields[index].typ
	}
	if index, ok := fields.plan.lowerIndex[strings.ToLower(key)]; ok {
		return fields.plan.fields[index].typ
	}
	return fields.plan.hidden[key]
}

// ElementType returns the type of the elements of a list or map type, or nil.
func ElementType(typ reflect.Type) reflect.Type {
	for typ != nil && registeredConverter(typ) == nil {
		switch typ.Kind() {
		case reflect.Pointer:
			typ = typ.Elem()
			continue
		case reflect.Slice, reflect.Array, reflect.Map:
			return typ.Elem()
		}
		break
	}
	return nil
}

// Convert returns what Decode stores for input in a field of type typ.
func Convert(typ reflect.Type, input any) (any, error) {
	value := reflect.New(typ).Elem()
	if err := decodeReflect(input, value, ""); err != nil {
		return nil, err
	}
	return value.Interface(), nil
}

var valuerType = reflect.TypeFor[driver.Valuer]()

// Length stands for a list or map of that many elements.
type Length int

// Stored returns what Decode stores for input in a field of type typ, in the
// form rules compare: a string, bool, int64, uint64, float64, decimal.Decimal
// or Length, or input itself if that makes no difference to them. ok is false
// for other types, and for an input that Decode rejects or ignores.
func Stored(typ reflect.Type, input any) (value any, ok bool) {
	if input == nil {
		return nil, false
	}
	for typ.Kind() == reflect.Pointer && registeredConverter(typ) == nil {
		typ = typ.Elem()
	}
	kind := typ.Kind()

	if registeredConverter(typ) == nil {
		// The types JSON has for the field, which nearly every value is of
		switch sent := input.(type) {
		case string:
			if kind == reflect.String || typ == nullStringType {
				return input, true
			}
		case float64:
			if kind == reflect.Float64 || isWholeNumber(sent) && fitsInteger(typ, sent) {
				return input, true
			}
		case bool:
			if kind == reflect.Bool {
				return input, true
			}
		case []any:
			if kind == reflect.Slice {
				return input, true
			}
		case map[string]any:
			if kind == reflect.Map {
				return input, true
			}
		}
		if kind == reflect.Float32 {
			// 0.1 is not 0.1 anymore in a float32
			typ = reflect.TypeFor[float64]()
		}
	}

	if kind == reflect.Interface ||
		kind == reflect.Struct && typ != decimalType && !typ.Implements(valuerType) && registeredConverter(typ) == nil {
		return nil, false
	}
	converted, err := Convert(typ, input)
	if err != nil {
		return nil, false
	}
	return comparableValue(reflect.ValueOf(converted))
}

func isWholeNumber(number float64) bool {
	return number == math.Trunc(number) && math.Abs(number) < 1<<53
}

func fitsInteger(typ reflect.Type, number float64) bool {
	switch typ.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return !typ.OverflowInt(int64(number))
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return number >= 0 && !typ.OverflowUint(uint64(number))
	}
	return false
}

func comparableValue(value reflect.Value) (any, bool) {
	for value.Kind() == reflect.Pointer {
		value = value.Elem()
	}
	switch value.Kind() {
	case reflect.String:
		return value.String(), true
	case reflect.Bool:
		return value.Bool(), true
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return value.Int(), true
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return value.Uint(), true
	case reflect.Float32, reflect.Float64:
		return value.Float(), true
	case reflect.Slice, reflect.Array, reflect.Map:
		return Length(value.Len()), true
	case reflect.Struct:
		switch value.Type() {
		case decimalType:
			return value.Interface(), true
		case nullStringType:
			return value.Interface().(null.String).String, true
		}
		// A column of one value, such as sql.NullInt64, sent as the object it is
		if valuer, ok := value.Interface().(driver.Valuer); ok {
			if column, err := valuer.Value(); err == nil && column != nil {
				return comparableValue(reflect.ValueOf(column))
			}
		}
	}
	return nil, false
}
