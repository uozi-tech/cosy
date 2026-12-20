package structcodec

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
)

func compilePlan(typ reflect.Type) (*decodePlan, error) {
	if typ.Kind() != reflect.Struct {
		return nil, fmt.Errorf("structcodec: cannot compile %s", typ)
	}

	plan := &decodePlan{typ: typ, hidden: make(map[string]reflect.Type)}
	walkFields(typ, nil, plan, map[reflect.Type]bool{typ: true})
	plan.index = make(map[string]int, len(plan.fields))
	plan.lowerIndex = make(map[string]int, len(plan.fields))
	for i := range plan.fields {
		field := &plan.fields[i]
		field.next = -1
		if first, ok := plan.index[field.name]; ok {
			// chain fields repeating a name so every one of them still
			// receives the input value
			last := first
			for plan.fields[last].next >= 0 {
				last = plan.fields[last].next
			}
			plan.fields[last].next = i
			if known := &plan.fields[first]; field.typ != known.typ && !slices.Contains(known.shadow, field.typ) {
				known.shadow = append(known.shadow, field.typ)
			}
		} else {
			plan.index[field.name] = i
		}
		lower := strings.ToLower(field.name)
		if _, ok := plan.lowerIndex[lower]; !ok {
			plan.lowerIndex[lower] = i
		}
	}
	return plan, nil
}

// walkFields flattens typ into the plan. ancestors holds the struct types
// currently being expanded: an embedded pointer to one of them (a recursive
// type such as `type Node struct{ *Node }`) is compiled as a plain named
// field instead of being expanded again, so compilation always terminates.
// A field tagged json:"-" has no key, as in encoding/json. An embedded struct
// with that tag is still expanded: its fields may have rules of their own.
func walkFields(typ reflect.Type, prefix []addressStep, plan *decodePlan, ancestors map[reflect.Type]bool) {
	for i := 0; i < typ.NumField(); i++ {
		field := typ.Field(i)
		tag := field.Tag.Get("json")
		parts := strings.Split(tag, ",")
		name := field.Name
		if len(parts) > 0 && parts[0] != "" {
			name = parts[0]
		}

		squash := field.Anonymous
		for _, option := range parts[1:] {
			if option == "squash" {
				squash = true
			}
		}

		steps := appendSteps(prefix, addressStep{offset: field.Offset})
		fieldType := field.Type
		if squash && fieldType.Kind() == reflect.Struct && !ancestors[fieldType] {
			ancestors[fieldType] = true
			walkFields(fieldType, steps, plan, ancestors)
			delete(ancestors, fieldType)
			continue
		}
		if squash && fieldType.Kind() == reflect.Pointer && fieldType.Elem().Kind() == reflect.Struct && !ancestors[fieldType.Elem()] {
			steps[len(steps)-1].ptrType = fieldType
			ancestors[fieldType.Elem()] = true
			walkFields(fieldType.Elem(), steps, plan, ancestors)
			delete(ancestors, fieldType.Elem())
			continue
		}

		if field.PkgPath != "" {
			continue
		}
		if tag == "-" {
			for directive := range strings.SplitSeq(field.Tag.Get("cosy"), ";") {
				if name, ok := strings.CutPrefix(directive, "json:"); ok {
					plan.hidden[name] = fieldType
				}
			}
			continue
		}
		plan.fields = append(plan.fields, fieldPlan{
			name:   name,
			typ:    fieldType,
			steps:  steps,
			decode: compileValueDecoder(fieldType),
		})
	}
}

func appendSteps(prefix []addressStep, step addressStep) []addressStep {
	steps := make([]addressStep, len(prefix)+1)
	copy(steps, prefix)
	steps[len(prefix)] = step
	return steps
}
