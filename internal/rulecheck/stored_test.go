package rulecheck

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/go-playground/validator/v10"
	"github.com/stretchr/testify/assert"
	"github.com/uozi-tech/cosy/internal/structcodec"
)

// validatorCannotTell names the rules validator panics on, which counts as a
// failure, though the value can be compared.
func validatorCannotTell(kind reflect.Kind, rule string) bool {
	switch kind {
	case reflect.Bool:
		return !slices.Contains([]string{"eq=0", "eq=1", "ne=0", "ne=1"}, rule)
	case reflect.Float64:
		return strings.HasPrefix(rule, "oneof") || strings.Contains(rule, "0x")
	case reflect.Slice, reflect.Array:
		return strings.HasPrefix(rule, "oneof") // a lone value that is one of them
	}
	return false
}

// For a field of known type a comparison passes exactly if validator accepts
// the value that the decoder stores, whatever type was sent.
func TestValidateMapMatchesValidatorOnTheStoredValue(t *testing.T) {
	type text string
	type level int
	type target struct {
		String  string
		Named   text
		Pointer *string
		Int     int
		Level   level
		Int8    *int8
		Uint    uint
		Uint8   uint8
		Float   float64
		Bool    bool
		Strings []string
		Ints    []int
		Bytes   []byte
		Array   [3]string
		Map     map[string]int
	}
	values := []any{
		"", "0", "1", "2", "18", "-5", "0x12", "1.5", "true", "abc", "你好", "99999999",
		float64(0), float64(1), float64(2), 1.9, -0.5, float64(-5), float64(18), float64(127), float64(128), float64(12345678), 1e300,
		int64(9007199254740993), uint64(18446744073709551615), json.Number("12345678901234567890123"),
		true, false, []any{}, []any{"1"}, []any{float64(1), "2", true}, map[string]any{}, map[string]any{"a": "1"},
		map[string]any{"a": float64(1), "b": float64(2)},
	}
	rules := []string{"oneof=1 2 18 abc", "oneof=-5 0"}
	for _, name := range []string{"min", "max", "gt", "gte", "lt", "lte", "len", "eq", "ne"} {
		for _, param := range []string{"0", "1", "2", "3", "18", "0x12"} {
			rules = append(rules, name+"="+param)
			if param != "0x12" { // which validator does not read for a float64
				rules = append(rules, "len=7|"+name+"="+param)
			}
		}
	}

	validate := validator.New()
	accepts := func(value any, rule string) (ok bool) {
		defer func() { _ = recover() }()
		return validate.Var(value, rule) == nil
	}
	typ := reflect.TypeFor[target]()
	compared := 0
	for field := range typ.Fields() {
		for _, value := range values {
			stored, err := structcodec.Convert(field.Type, value)
			if err != nil {
				continue
			}
			// validator compares the fields of a struct, not what they point to
			if pointer := reflect.ValueOf(stored); pointer.Kind() == reflect.Pointer {
				stored = pointer.Elem().Interface()
			}
			for _, rule := range rules {
				if validatorCannotTell(field.Type.Kind(), rule) {
					continue
				}
				failures := ValidateMap(validate, map[string]any{field.Name: value}, map[string]any{field.Name: rule}, typ)
				assert.Equal(t, accepts(stored, rule), len(failures) == 0, "%s: %T %v stored as %v, %s", field.Name, value, value, stored, rule)
				compared++
			}
		}
	}
	assert.Greater(t, compared, 20_000)
}
