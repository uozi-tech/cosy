package rulecheck

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/go-playground/validator/v10"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
)

type shadowedBase struct {
	Rank   int            `json:"rank"`
	Detail map[string]int `json:"detail"`
}

type shadowing struct {
	shadowedBase
	Rank   string            `json:"rank"`
	Detail map[string]string `json:"detail"`
}

// Containers and combinations of rules in which the stored value used to slip
// past the check.
func TestValidateMapJudgesWhatContainersStore(t *testing.T) {
	type target struct {
		shadowing
		Counts  map[string]int
		Numbers map[int]string
		Lists   []map[string]int
		Ints    []int
		Price   decimal.Decimal
		Age     int
	}
	tests := []struct {
		field, rule, value string
		valid              bool
	}{
		{"Counts", "dive,keys,max=5,endkeys,max=10", `{"a":"99999999"}`, false},
		{"Counts", "dive,keys,max=5,endkeys,max=10", `{"a":"9"}`, true},
		{"Counts", "dive,keys,max=5,endkeys,max=10", `{"abcdef":"9"}`, false},
		{"Counts", "dive,keys,max=5,endkeys", `{"a":"99999999"}`, true},
		{"Counts", "dive,keys,max=5,endkeys", `{"abcdef":1}`, false},
		{"Counts", "max=1,dive,keys,required,endkeys,required,min=2", `{"a":"0x2"}`, true},
		{"Counts", "dive,keys,max=5", `{"a":1}`, true}, // endkeys is missing
		{"Numbers", "dive,keys,max=5,endkeys,min=2", `{"4":"ab"}`, true},
		{"Numbers", "dive,keys,max=5,endkeys,min=2", `{"0x10":"ab"}`, false},
		{"Numbers", "dive,keys,max=5,endkeys,min=2", `{"4":7}`, false},

		{"Numbers", "min=3", `{"1":"a","01":"b","0x1":"c"}`, false},
		{"Numbers", "len=1", `{"1":"a","01":"b","0x1":"c"}`, true},
		{"Numbers", "max=1", `{"1":"a","2":"b"}`, false},
		{"Counts", "min=3", `{"1":1,"01":1,"0x1":1}`, true},

		// The decoder merges a list of objects into a map, and makes a list of
		// one out of an object
		{"Counts", "dive,max=10", `[{"a":"9"},{"b":"99999999"}]`, false},
		{"Counts", "dive,max=10", `[{"a":"9"},{"b":10}]`, true},
		{"Counts", "dive,keys,max=1,endkeys,max=10", `[{"a":"9"},{"bc":1}]`, false},
		{"Lists", "dive,max=2", `{"a":1,"b":1,"c":1}`, false},
		{"Lists", "dive,max=3,dive,max=1", `{"a":1,"b":1,"c":"1"}`, true},
		{"Lists", "dive,max=3,dive,max=1", `{"a":1,"b":"22"}`, false},
		{"Lists", "dive,required", `{}`, true},

		// One element that only validator can judge says nothing about the rest
		{"Ints", "dive,max=150", `[null,"99999999"]`, false},

		{"rank", "max=150", `"99999999"`, false},
		{"rank", "max=2", `"18"`, false},
		{"rank", "max=2", `"2"`, true},
		{"detail", "dive,max=2", `{"a":"18"}`, false},

		{"Price", "lte=1|eq=5", `"1.00000000000000000001"`, false},
		{"Price", "lte=1|eq=5", `"5.00000000000000000001"`, false},
		{"Price", "lte=1|eq=5", `"5.0"`, true},
		{"Price", "lte=1|oneof=5 6", `"6.0"`, true},
		{"Price", "isdefault|min=5", `"1e-400"`, false},
		{"Price", "isdefault|min=5", `"0"`, true},
		{"Price", "isdefault|min=5", `5`, true},
		{"Age", "isdefault|min=5", `"0"`, true},
		{"Age", "isdefault|min=5", `"4"`, false},
		{"Age", "len=7|min=0x12", `18`, true},
	}
	validate := validator.New()
	for _, tt := range tests {
		t.Run(tt.field+" "+tt.rule+" "+tt.value, func(t *testing.T) {
			var value any
			if err := json.Unmarshal([]byte(tt.value), &value); err != nil {
				t.Fatal(err)
			}
			failures := ValidateMap(validate, map[string]any{tt.field: value}, map[string]any{tt.field: tt.rule}, reflect.TypeFor[target]())
			assert.Equal(t, tt.valid, len(failures) == 0)
		})
	}
}

func TestValidateMapJudgesNestedObjectsOfEveryShadowedField(t *testing.T) {
	rules := map[string]any{"detail": map[string]any{"a": "max=2"}}
	validate := validator.New()
	target := reflect.TypeFor[shadowing]()
	assert.Empty(t, ValidateMap(validate, map[string]any{"detail": map[string]any{"a": "2"}}, rules, target))
	assert.NotEmpty(t, ValidateMap(validate, map[string]any{"detail": map[string]any{"a": "18"}}, rules, target))
	assert.NotEmpty(t, ValidateMap(validate, map[string]any{"detail": map[string]any{"a": "222"}}, rules, target))
}
