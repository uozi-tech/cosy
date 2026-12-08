package cosy

import (
	"reflect"
	"strings"

	"github.com/spf13/cast"
	"github.com/uozi-tech/cosy/settings"
	"github.com/uozi-tech/cosy/valid"
)

// NoTrimRule is the rule token that exempts a field from the default trimming
// of incoming strings. It is a no-op for validation, so it can sit next to
// other rules: cosy:"add:required,notrim", binding:"required,notrim" or
// SetValidRules(gin.H{"password": "required,notrim"}).
const NoTrimRule = "notrim"

// maxTrimDepth bounds the walk over a BindAndValid target. A decoded body is
// already capped by the JSON decoder's nesting limit; this only guards against
// a cyclic graph the caller pre-populated in the target.
const maxTrimDepth = 10000

func payloadTrimEnabled() bool {
	return !settings.ServerSettings.DisablePayloadTrim
}

// hasNoTrim reports whether rule carries the notrim token.
func hasNoTrim(rule string) bool {
	if !strings.Contains(rule, NoTrimRule) {
		return false
	}
	for token := range strings.SplitSeq(rule, ",") {
		if token == NoTrimRule {
			return true
		}
	}
	return false
}

// trimPayload applies valid.TrimText to every string of data a rule covers,
// in place, unless that rule opts out with notrim. Fields without a rule are
// left alone: the pipeline drops them right after validation anyway.
func trimPayload(data map[string]any, rules map[string]any) {
	if !payloadTrimEnabled() {
		return
	}
	trimRuledFields(data, rules)
}

func trimRuledFields(data map[string]any, rules map[string]any) {
	for field, rule := range rules {
		value, ok := data[field]
		if !ok {
			continue
		}
		if nestedRules, ok := rule.(map[string]any); ok {
			switch nested := value.(type) {
			case map[string]any:
				trimRuledFields(nested, nestedRules)
			case []any:
				for _, item := range nested {
					if item, ok := item.(map[string]any); ok {
						trimRuledFields(item, nestedRules)
					}
				}
			}
			continue
		}
		if hasNoTrim(cast.ToString(rule)) {
			continue
		}
		data[field] = trimJSONValue(value)
	}
}

// trimJSONValue trims the strings of a decoded JSON value: maps and slices are
// updated in place, a string is returned trimmed.
func trimJSONValue(value any) any {
	switch value := value.(type) {
	case string:
		return valid.TrimText(value)
	case []any:
		for i := range value {
			value[i] = trimJSONValue(value[i])
		}
	case map[string]any:
		for k := range value {
			value[k] = trimJSONValue(value[k])
		}
	}
	return value
}

// trimTarget trims every exported string reachable from a BindAndValid
// target, skipping fields tagged json:"-" (not part of the request) and fields
// whose binding tag carries notrim.
func trimTarget(target any) {
	if !payloadTrimEnabled() {
		return
	}
	trimValue(reflect.ValueOf(target), 0)
}

func trimValue(v reflect.Value, depth int) {
	if depth > maxTrimDepth || !v.IsValid() {
		return
	}
	switch v.Kind() {
	case reflect.String:
		if v.CanSet() {
			if trimmed := valid.TrimText(v.String()); len(trimmed) != v.Len() {
				v.SetString(trimmed)
			}
		}
	case reflect.Pointer:
		if !v.IsNil() {
			trimValue(v.Elem(), depth+1)
		}
	case reflect.Interface:
		if v.IsNil() {
			return
		}
		elem := v.Elem()
		if elem.Kind() == reflect.Pointer {
			trimValue(elem, depth+1)
			return
		}
		if !v.CanSet() || !mayHoldString(elem.Type()) {
			return
		}
		// The dynamic value is not addressable: trim a copy and store it back.
		copied := reflect.New(elem.Type()).Elem()
		copied.Set(elem)
		trimValue(copied, depth+1)
		v.Set(copied)
	case reflect.Struct:
		t := v.Type()
		for i := range t.NumField() {
			field := t.Field(i)
			if !field.IsExported() || field.Tag.Get("json") == "-" || hasNoTrim(field.Tag.Get("binding")) {
				continue
			}
			trimValue(v.Field(i), depth+1)
		}
	case reflect.Slice, reflect.Array:
		if !mayHoldString(v.Type().Elem()) {
			return
		}
		for i := range v.Len() {
			trimValue(v.Index(i), depth+1)
		}
	case reflect.Map:
		if v.IsNil() || !mayHoldString(v.Type().Elem()) {
			return
		}
		elemType := v.Type().Elem()
		for _, key := range v.MapKeys() {
			copied := reflect.New(elemType).Elem()
			copied.Set(v.MapIndex(key))
			trimValue(copied, depth+1)
			v.SetMapIndex(key, copied)
		}
	}
}

// mayHoldString reports whether a value of type t can reach a string. Scalar
// kinds are ruled out so []byte, []int and the like are not walked element by
// element; composite kinds are assumed to, which keeps recursive types safe.
func mayHoldString(t reflect.Type) bool {
	switch t.Kind() {
	case reflect.Bool,
		reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr,
		reflect.Float32, reflect.Float64, reflect.Complex64, reflect.Complex128,
		reflect.Chan, reflect.Func, reflect.UnsafePointer:
		return false
	}
	return true
}
