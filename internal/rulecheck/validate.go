package rulecheck

import (
	"errors"
	"fmt"
	"reflect"

	"github.com/go-playground/validator/v10"
	"github.com/uozi-tech/cosy/internal/structcodec"
)

var errFailed = errors.New("validation failed")

// ValidateMap validates map values with globally cached compiled rule strings.
// target is the type data is going to be decoded into, or nil if unknown.
func ValidateMap(validate *validator.Validate, data map[string]any, rules map[string]any, target reflect.Type) map[string]any {
	var failures map[string]any
	fail := func(field string, failure any) {
		if failures == nil {
			failures = make(map[string]any)
		}
		failures[field] = failure
	}

	fields := structcodec.FieldsOf(target)
	for field, rawRule := range rules {
		switch rule := rawRule.(type) {
		case map[string]any:
			fieldType, others := fields.Types(field)
			failure := validateNested(validate, data[field], rule, fieldType)
			for i := 0; i < len(others) && failure == nil; i++ {
				failure = validateNested(validate, data[field], rule, others[i])
			}
			if failure != nil {
				fail(field, failure)
			}
		case string:
			compiled := getRule(rule)
			if compiled.err != nil {
				fail(field, compiled.err)
				continue
			}
			value := data[field]
			var fieldType reflect.Type
			var others []reflect.Type
			if compiled.typed && value != nil {
				fieldType, others = fields.Types(field)
			}
			result := evaluate(validate, compiled.checks, value, fieldType)
			for i := 0; i < len(others) && result == checkPass; i++ {
				result = evaluate(validate, compiled.checks, value, others[i])
			}
			if result == checkUnsupported {
				result = runFallback(validate, value, rule)
			}
			if result == checkFail {
				fail(field, errFailed)
			}
		}
	}
	return failures
}

// validateNested validates an object, or each object of a list. An absent one
// is like an empty one: it breaks only the rules that require something in it.
func validateNested(validate *validator.Validate, data any, rules map[string]any, target reflect.Type) any {
	switch data := data.(type) {
	case nil:
		return validateObject(validate, nil, rules, target)
	case map[string]any:
		return validateObject(validate, data, rules, target)
	case []map[string]any:
		for _, object := range data {
			if failure := validateObject(validate, object, rules, target); failure != nil {
				return failure
			}
		}
		return nil
	case []any:
		for _, element := range data {
			object, ok := element.(map[string]any)
			if !ok {
				return fmt.Errorf("%T is not an object to dive", element)
			}
			if failure := validateObject(validate, object, rules, target); failure != nil {
				return failure
			}
		}
		return nil
	default:
		return fmt.Errorf("%T is not an object to dive", data)
	}
}

func validateObject(validate *validator.Validate, data, rules map[string]any, target reflect.Type) any {
	if failures := ValidateMap(validate, data, rules, target); len(failures) != 0 {
		return failures
	}
	return nil
}

// evaluate runs the checks on a value until one decides about it. target is the
// type of its field, or nil. checkUnsupported leaves the decision to validator.
func evaluate(validate *validator.Validate, checks []check, value any, target reflect.Type) checkResult {
	var stored any
	var known, isText, isLength bool
	if target != nil {
		stored, known = structcodec.Stored(target, value)
		_, isText = stored.(string)
		_, isLength = stored.(structcodec.Length)
	}
	value = sentValue(value)

	for i := range checks {
		check := &checks[i]
		var result checkResult
		switch {
		case check.dive != nil:
			result = check.dive.evaluate(validate, value, target)
		case known && check.stored != nil && !(isLength && check.omits):
			result = check.stored(validate, stored)
		case isText && !check.literal:
			result = check.sent(validate, stored)
		default:
			result = check.sent(validate, value)
		}
		switch result {
		case checkPass:
		case checkSkip:
			return checkPass
		default:
			return result
		}
	}
	return checkPass
}

// diveRule holds the rules of the elements of a collection, and of the keys of
// a map. Elements of a []any and of a map[string]any are interface-wrapped from
// validator's point of view, so they use the nullable check set (required fails
// only on nil, omitempty skips only nil); []string elements keep zero-value
// semantics.
type diveRule struct {
	checks, nullableChecks []check
	rule                   string

	hasKeys   bool
	keyChecks []check
	keyRule   string
}

func (dive *diveRule) evaluate(validate *validator.Validate, value any, target reflect.Type) checkResult {
	kind, keyType, elementType := structcodec.Container(target)
	switch values := value.(type) {
	case []any:
		if kind == reflect.Map {
			// The decoder merges a list of objects into one map
			for _, object := range values {
				if result := dive.evaluate(validate, object, target); result != checkPass {
					return result
				}
			}
			return checkPass
		}
		if dive.hasKeys {
			return checkUnsupported
		}
		for _, element := range values {
			if result := dive.evaluateElement(validate, element, elementType); result != checkPass {
				return result
			}
		}
	case []string:
		if dive.hasKeys {
			return checkUnsupported
		}
		for _, element := range values {
			if result := evaluate(validate, dive.checks, element, elementType); result != checkPass {
				return result
			}
		}
	case map[string]any:
		if kind == reflect.Slice || kind == reflect.Array {
			// The decoder makes a list of one out of an object, if it is not empty
			if len(values) == 0 {
				return checkPass
			}
			return dive.evaluate(validate, []any{values}, target)
		}
		for key, element := range values {
			result := evaluate(validate, dive.keyChecks, key, keyType)
			if result == checkUnsupported {
				result = runFallback(validate, key, dive.keyRule)
			}
			if result == checkPass {
				result = dive.evaluateElement(validate, element, elementType)
			}
			if result != checkPass {
				return result
			}
		}
	default:
		return checkUnsupported
	}
	return checkPass
}

// evaluateElement leaves to validator only the one element that it has to
// judge: the others are to be judged as they are stored.
func (dive *diveRule) evaluateElement(validate *validator.Validate, element any, target reflect.Type) checkResult {
	result := evaluate(validate, dive.nullableChecks, element, target)
	if result == checkUnsupported {
		return runFallback(validate, []any{sentValue(element)}, "dive,"+dive.rule)
	}
	return result
}
