package cosy

import (
	"net/http"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/uozi-tech/cosy/internal/rulecheck"
)

func TestSetValidRulesTakesOutDbUnique(t *testing.T) {
	for rule, want := range map[string]string{
		"required,db_unique":        "required",
		"db_unique,required":        "required",
		"required,db_unique,max=10": "required,max=10",
		"db_unique":                 "",
	} {
		t.Run(rule, func(t *testing.T) {
			rules := gin.H{"name": rule}
			context, _ := newJSONTestContext(t, http.MethodPost, "/models", `{"name":"a"}`)
			core := Core[validationContractModel](context).SetValidRules(rules)

			assert.Equal(t, gin.H{"name": rule}, rules, "the map of the caller is left alone")
			assert.Equal(t, []string{"name"}, core.unique)
			assert.Equal(t, gin.H{"name": want}, core.rules)
			assert.Empty(t, rulecheck.ValidateMap(v, map[string]any{"name": "a"}, core.rules, nil))
		})
	}

	context, _ := newJSONTestContext(t, http.MethodPost, "/models", `{}`)
	core := Core[validationContractModel](context).SetValidRules(gin.H{"name": "oneof=db_unique none"})
	assert.Empty(t, core.unique)
	assert.Equal(t, gin.H{"name": "oneof=db_unique none"}, core.rules)
}

// Rules are often a package variable: concurrent requests must not write to it.
func TestSetValidRulesOnlyReadsTheRules(t *testing.T) {
	rules := gin.H{"name": "required,db_unique", "nested": gin.H{"a": "required", "deep": gin.H{"b": "omitempty"}}}
	for range 8 {
		t.Run("", func(t *testing.T) {
			t.Parallel()
			context, _ := newJSONTestContext(t, http.MethodPost, "/models", `{}`)
			core := Core[validationContractModel](context)
			for range 100 {
				core.SetValidRules(rules)
			}
			core.rules["nested"].(map[string]any)["a"] = "changed"
			assert.Equal(t, gin.H{"a": "required", "deep": gin.H{"b": "omitempty"}}, rules["nested"])
		})
	}
}

func TestValidateNestedRules(t *testing.T) {
	nested := map[string]any{"nickname": "required,max=5", "points": "omitempty,max=10"}
	for name, rules := range map[string]gin.H{
		"map":   {"profile": nested, "profiles": nested},
		"gin.H": {"profile": gin.H(nested), "profiles": gin.H(nested)},
	} {
		t.Run(name, func(t *testing.T) {
			good, bad := `{"nickname":"abc"}`, `{"nickname":"abcdef"}`
			wrongType := `{"nickname":"abc","points":"99"}`
			assert.Empty(t, typedErrors(t, rules, `{"profile":`+good+`,"profiles":[`+good+`,`+good+`]}`))
			assert.Empty(t, typedErrors(t, rules, `{"profile":`+good+`,"profiles":[]}`))
			for _, profile := range []string{bad, wrongType, `{}`, `null`, `"text"`, `7`} {
				assert.Equal(t, gin.H{"profile": nested},
					typedErrors(t, rules, `{"profile":`+profile+`,"profiles":[]}`), profile)
			}
			for _, profiles := range []string{`[` + good + `,` + bad + `]`, `[` + bad + `,` + good + `]`, `[` + wrongType + `]`, `[null]`, `["text"]`, `[[` + good + `]]`, `{}`} {
				assert.Equal(t, gin.H{"profiles": nested},
					typedErrors(t, rules, `{"profile":`+good+`,"profiles":`+profiles+`}`), profiles)
			}
		})
	}

	// An absent object only breaks the rules that require something in it
	optional := gin.H{"profile": gin.H{"nickname": "omitempty,max=5"}}
	assert.Empty(t, typedErrors(t, optional, `{}`))
	assert.Empty(t, typedErrors(t, optional, `{"profile":null}`))
}

func TestValidateDropsNestedKeysWithoutRule(t *testing.T) {
	body := `{
		"profile": {"nickname":"a","role":"admin","-":"secret","Nickname":"b"},
		"profiles": [{"nickname":"a","role":"admin"},{"role":"admin"}],
		"tags": ["kept"],
		"any": {"nickname":"whole","role":"object"}
	}`
	rules := gin.H{
		"profile":  gin.H{"nickname": "required"},
		"profiles": map[string]any{"nickname": "omitempty"},
		"tags":     "omitempty",
		"any":      "omitempty",
	}
	want := map[string]any{
		"profile":  map[string]any{"nickname": "a"},
		"profiles": []any{map[string]any{"nickname": "a"}, map[string]any{}},
		"tags":     []any{"kept"},
		"any":      map[string]any{"nickname": "whole", "role": "object"},
	}

	context, _ := newJSONTestContext(t, http.MethodPost, "/models", body)
	core := Core[typedModel](context).SetValidRules(rules)
	assert.Empty(t, core.validate())
	assert.Equal(t, want, core.Payload)

	context, _ = newJSONTestContext(t, http.MethodPut, "/models", `{"ids":["1"],"data":`+body+`}`)
	core = Core[typedModel](context).SetValidRules(rules)
	assert.Empty(t, validateBatchUpdate(core))
	assert.Equal(t, want, core.Payload["data"])
}
