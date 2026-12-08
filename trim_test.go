package cosy

import (
	"net/http"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/uozi-tech/cosy/settings"
)

func newTrimContext(t *testing.T, body string, rules gin.H) *Ctx[validationPayload] {
	t.Helper()
	context, _ := newJSONTestContext(t, http.MethodPost, "/models", body)
	return Core[validationPayload](context).SetValidRules(rules)
}

func withPayloadTrimDisabled(t *testing.T) {
	t.Helper()
	prev := settings.ServerSettings.DisablePayloadTrim
	settings.ServerSettings.DisablePayloadTrim = true
	t.Cleanup(func() { settings.ServerSettings.DisablePayloadTrim = prev })
}

func TestValidateTrimsStringsByDefault(t *testing.T) {
	body := `{"no":"000013907978\ufeff","name":" \u3000Alice\u200b ","tags":[" a ","b\u00a0",1],` +
		`"meta":{"k":" v "},"count":3,"password":" secret "}`
	c := newTrimContext(t, body, gin.H{
		"no":       "required",
		"name":     "required,max=5",
		"tags":     "omitempty",
		"meta":     "omitempty",
		"count":    "omitempty",
		"password": "required,notrim",
	})

	errs := c.validate()
	require.Empty(t, errs)
	assert.Equal(t, "000013907978", c.Payload["no"])
	assert.Equal(t, "Alice", c.Payload["name"], "max=5 must see the trimmed value")
	assert.Equal(t, []any{"a", "b", float64(1)}, c.Payload["tags"])
	assert.Equal(t, map[string]any{"k": "v"}, c.Payload["meta"])
	assert.Equal(t, float64(3), c.Payload["count"])
	assert.Equal(t, " secret ", c.Payload["password"], "notrim keeps the value as sent")
}

func TestValidateRequiredRejectsBlankAfterTrim(t *testing.T) {
	c := newTrimContext(t, `{"name":" \ufeff\u200b "}`, gin.H{"name": "required"})

	errs := c.validate()
	assert.Equal(t, gin.H{"name": "required"}, errs)
}

func TestValidateTrimsNestedRules(t *testing.T) {
	body := `{"profile":{"city":" Paris\ufeff","raw":" x "}}`
	c := newTrimContext(t, body, gin.H{
		"profile": map[string]any{"city": "required", "raw": "omitempty,notrim"},
	})

	require.Empty(t, c.validate())
	assert.Equal(t, map[string]any{"city": "Paris", "raw": " x "}, c.Payload["profile"])
}

// Arrays of objects under nested rules are trimmed element by element.
// (rulecheck.ValidateMap does not dive into a decoded []any, so this calls the
// trimming step directly.)
func TestTrimPayloadNestedRuleArray(t *testing.T) {
	data := map[string]any{"items": []any{map[string]any{"sku": "A1\ufeff"}, map[string]any{"sku": " B2"}, "x "}}
	trimPayload(data, map[string]any{"items": map[string]any{"sku": "required"}})

	assert.Equal(t, []any{map[string]any{"sku": "A1"}, map[string]any{"sku": "B2"}, "x "}, data["items"])
}

func TestValidateTrimDisabledBySetting(t *testing.T) {
	withPayloadTrimDisabled(t)
	c := newTrimContext(t, `{"name":" Alice\ufeff"}`, gin.H{"name": "required"})

	require.Empty(t, c.validate())
	assert.Equal(t, " Alice\ufeff", c.Payload["name"])
}

func TestValidateBatchUpdateTrimsData(t *testing.T) {
	c := newTrimContext(t, `{"ids":[1],"data":{"name":"G685169117 ","bio":" keep "}}`,
		gin.H{"name": "omitempty", "bio": "omitempty,notrim"})

	require.Empty(t, validateBatchUpdate(c))
	assert.Equal(t, map[string]any{"name": "G685169117", "bio": " keep "}, c.Payload["data"])
}

type trimBindChild struct {
	Code string `json:"code"`
}

type trimLabel string

type trimBindTarget struct {
	No       string            `json:"no" binding:"required"`
	Password string            `json:"password" binding:"required,notrim"`
	Label    trimLabel         `json:"label"`
	Ptr      *string           `json:"ptr"`
	Child    trimBindChild     `json:"child"`
	Children []*trimBindChild  `json:"children"`
	Names    []string          `json:"names"`
	Attrs    map[string]string `json:"attrs"`
	Extra    any               `json:"extra"`
	Raw      []byte            `json:"raw"`
	Internal string            `json:"-"`
	hidden   string
}

func TestBindAndValidTrimsStruct(t *testing.T) {
	body := `{"no":"000013907978\ufeff","password":" pw ","label":" L ","ptr":" p ",` +
		`"child":{"code":" c1 "},"children":[{"code":"c2\u200b"},null],"names":[" n1","n2 "],` +
		`"attrs":{"a":" x "},"extra":{"deep":[" y "]},"raw":"IGEg"}`
	context, _ := newJSONTestContext(t, http.MethodPost, "/bind", body)
	target := trimBindTarget{Internal: " server ", hidden: " h "}

	require.True(t, BindAndValid(context, &target))
	assert.Equal(t, "000013907978", target.No)
	assert.Equal(t, " pw ", target.Password)
	assert.Equal(t, trimLabel("L"), target.Label)
	require.NotNil(t, target.Ptr)
	assert.Equal(t, "p", *target.Ptr)
	assert.Equal(t, "c1", target.Child.Code)
	require.Len(t, target.Children, 2)
	assert.Equal(t, "c2", target.Children[0].Code)
	assert.Nil(t, target.Children[1])
	assert.Equal(t, []string{"n1", "n2"}, target.Names)
	assert.Equal(t, map[string]string{"a": "x"}, target.Attrs)
	assert.Equal(t, map[string]any{"deep": []any{"y"}}, target.Extra)
	assert.Equal(t, []byte(" a "), target.Raw, "byte slices are data, not text")
	assert.Equal(t, " server ", target.Internal, `json:"-" fields are not request input`)
	assert.Equal(t, " h ", target.hidden)
}

func TestBindAndValidRequiredRejectsBlankAfterTrim(t *testing.T) {
	context, recorder := newJSONTestContext(t, http.MethodPost, "/bind", `{"no":"\ufeff ","password":"x"}`)
	var target trimBindTarget

	assert.False(t, BindAndValid(context, &target))
	assert.Equal(t, http.StatusNotAcceptable, recorder.Code)
}

type trimBindOptional struct {
	Content *string `json:"content" binding:"notrim"`
	Extra   any     `json:"extra" binding:"notrim"`
}

// A bare notrim must not turn an absent pointer or interface field into a
// validation failure: it is a no-op rule, not an implicit required.
func TestBindAndValidNoTrimAllowsNilPointer(t *testing.T) {
	context, recorder := newJSONTestContext(t, http.MethodPost, "/bind", `{}`)
	var target trimBindOptional

	require.True(t, BindAndValid(context, &target), recorder.Body.String())
	assert.Nil(t, target.Content)
	assert.Nil(t, target.Extra)

	context, recorder = newJSONTestContext(t, http.MethodPost, "/bind", `{"content":" c\n","extra":" e "}`)
	target = trimBindOptional{}

	require.True(t, BindAndValid(context, &target), recorder.Body.String())
	require.NotNil(t, target.Content)
	assert.Equal(t, " c\n", *target.Content)
	assert.Equal(t, " e ", target.Extra)
}

func TestBindAndValidTrimsMapTarget(t *testing.T) {
	context, _ := newJSONTestContext(t, http.MethodPost, "/bind", `{"a":" x ","b":[" y "]}`)
	target := map[string]any{}

	require.True(t, BindAndValid(context, &target))
	assert.Equal(t, map[string]any{"a": "x", "b": []any{"y"}}, target)
}

func TestHasNoTrim(t *testing.T) {
	assert.True(t, hasNoTrim("notrim"))
	assert.True(t, hasNoTrim("required,notrim,max=10"))
	assert.False(t, hasNoTrim("required"))
	assert.False(t, hasNoTrim("oneof=notrimmed other"))
	assert.False(t, hasNoTrim(""))
}
