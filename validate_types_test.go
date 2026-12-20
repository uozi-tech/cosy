package cosy

import (
	"database/sql"
	"database/sql/driver"
	"net/http"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/guregu/null/v6"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
)

type typedProfile struct {
	Nickname string `json:"nickname"`
	Points   int    `json:"points"`
	Role     string `json:"role"`
	Secret   string `json:"-"`
}

type typedLevel int

type typedModel struct {
	Password string            `json:"password"`
	Hidden   string            `json:"-" cosy:"json:hidden;add:required"`
	Age      int               `json:"age"`
	AgePtr   *int              `json:"age_ptr"`
	Level    typedLevel        `json:"level"`
	Stock    uint              `json:"stock"`
	Ratio    float64           `json:"ratio"`
	Small    float32           `json:"small"`
	Price    decimal.Decimal   `json:"price"`
	Enabled  bool              `json:"enabled"`
	Note     null.String       `json:"note"`
	Tags     []string          `json:"tags"`
	Scores   []int             `json:"scores"`
	Labels   map[string]string `json:"labels"`
	Bytes    []byte            `json:"bytes"`
	Any      any               `json:"any"`
	Profile  typedProfile      `json:"profile"`
	Profiles []*typedProfile   `json:"profiles"`
}

func typedErrors(t *testing.T, rules gin.H, body string) gin.H {
	t.Helper()
	context, _ := newJSONTestContext(t, http.MethodPost, "/models", body)
	return Core[typedModel](context).SetValidRules(rules).validate()
}

// The rules judge the value that is going to be stored, whatever JSON type it
// was sent as.
func TestValidateJudgesTheStoredValue(t *testing.T) {
	tests := []struct {
		field, rule, value string
		valid              bool
	}{
		// The cases of the audit
		{"password", "min=8", `8`, false},
		{"password", "min=8", `12345678`, true},
		{"age", "max=150", `"99999999"`, false},
		{"age", "max=150", `"18"`, true},
		{"age", "min=0", `"-5"`, false},
		{"age", "min=5", `"18"`, true},
		{"price", "max=100", `"1e9999"`, false},
		{"price", "max=100", `"99.99"`, true},
		{"price", "min=0.01", `"-1e9999"`, false},
		{"price", "min=0.01", `"1e-9999"`, false},

		{"password", "omitempty,min=8", `0`, false},
		{"password", "omitempty,min=8", `false`, false},
		{"password", "omitempty,min=8", `""`, true},
		{"password", "max=3", `12345`, false},
		{"password", "len=1", `1234`, false},
		{"password", "len=4", `1234`, true},
		{"password", "ne=1234", `1234`, false},
		{"password", "eq=1234", `1234`, true},
		{"password", "gt=2", `12`, false},
		{"password", "oneof=1 2", `2`, true},
		{"password", "oneof=1 2", `3`, false},
		{"password", "min=8|eq=root", `8`, false},
		{"password", "startsnotwith=1", `123`, false},
		{"password", "safety_text", `123`, true},
		{"hidden", "min=8", `8`, false},
		{"hidden", "min=8", `"12345678"`, true},
		{"note", "omitempty,max=3", `"abcd"`, false},

		{"age_ptr", "max=150", `"200"`, false},
		{"age", "gt=0", `0.5`, false},
		{"age", "gte=18", `"17"`, false},
		{"age", "gte=18", `"18"`, true},
		{"age", "lt=10", `"10"`, false},
		{"age", "lte=10", `"11"`, false},
		{"age", "lte=10", `"0xa"`, true},
		{"age", "len=2", `"18"`, false},
		{"age", "eq=18", `"18"`, true},
		{"age", "eq=18", `"0x12"`, true},
		{"age", "ne=18", `"0x12"`, false},
		{"age", "oneof=1 2", `1`, true},
		{"age", "oneof=1 2", `"2"`, true},
		{"age", "oneof=1 2", `3`, false},
		{"age", "oneof=-1 1", `-1`, true},
		{"age", "max=99.5", `99`, true},
		{"age", "max=99.5", `"100"`, false},
		{"age", "max=10", `true`, true},
		{"age", "min=0,max=150|eq=999", `"999"`, true},
		{"age", "min=0,max=150|eq=999", `"9999"`, false},
		{"age", "max=9007199254740992", `9007199254740993`, false},
		{"level", "oneof=1 2 3", `2`, true},
		{"level", "max=3", `"10"`, false},
		{"stock", "min=-1", `"5"`, true},
		{"stock", "max=10", `"11"`, false},

		{"ratio", "max=1", `"1.5"`, false},
		{"ratio", "max=1.5", `"1.5"`, true},
		{"ratio", "oneof=0.50 1", `0.5`, true},
		{"ratio", "oneof=0.50 1", `"0.50"`, true},
		{"small", "max=0.1", `0.1`, true},
		{"small", "max=0.1", `"0.1"`, true},
		{"price", "oneof=0.50 1", `"0.50"`, true},
		{"price", "oneof=0.50 1", `0.5`, true},
		{"price", "gt=0", `"0"`, false},
		{"price", "omitempty,gt=0", `"0"`, true},
		{"price", "max=100|eq=999", `"500"`, false},
		{"price", "max=100|eq=999", `"999"`, true},

		{"enabled", "eq=true", `true`, true},
		{"enabled", "ne=true", `"1"`, false},
		{"enabled", "oneof=true false", `true`, true},

		{"tags", "max=2", `["a","b","c"]`, false},
		{"tags", "max=2", `["abc"]`, true},
		{"tags", "min=3", `"abc"`, false},
		{"tags", "omitempty,min=3", `""`, true},
		{"tags", "min=2|eq=3", `"abc"`, false},
		{"tags", "dive,min=3", `[7]`, false},
		{"tags", "dive,min=3", `[777]`, true},
		{"tags", "dive,required", `["a"]`, true},
		{"scores", "dive,max=100", `["99999"]`, false},
		{"scores", "dive,max=100", `["99",1]`, true},
		{"labels", "dive,min=3", `{"a":7}`, false},
		{"labels", "dive,min=3", `{"a":"abc"}`, true},
		{"labels", "max=1", `{"a":"b","c":"d"}`, false},
		{"labels", "dive,keys,max=1,endkeys,min=1", `{"a":"b"}`, true},
		{"bytes", "max=3", `"你好"`, false},
	}
	for _, tt := range tests {
		t.Run(tt.field+" "+tt.rule+" "+tt.value, func(t *testing.T) {
			rules := gin.H{tt.field: tt.rule}
			errs := typedErrors(t, rules, `{"`+tt.field+`":`+tt.value+`}`)
			if tt.valid {
				assert.Empty(t, errs)
			} else {
				assert.Equal(t, rules, errs)
			}

			context, _ := newJSONTestContext(t, http.MethodPut, "/models", `{"ids":["1"],"data":{"`+tt.field+`":`+tt.value+`}}`)
			assert.Equal(t, !tt.valid, len(validateBatchUpdate(Core[typedModel](context).SetValidRules(rules))) > 0, "batch")
		})
	}
}

// Without a field to look at, and for a value that the decoder is going to
// reject, the rules judge what was sent.
func TestValidateJudgesTheSentValueOfAnUnknownType(t *testing.T) {
	tests := []struct {
		field, rule, value string
		valid              bool
	}{
		{"virtual", "min=8", `8`, true},
		{"virtual", "max=150", `"99999999"`, true},
		{"virtual", "gt=5", `"123456"`, true},
		{"virtual", "gt=5", `6`, true},
		{"virtual", "oneof=1 2", `2`, true},
		{"virtual", "oneof=1 2", `3`, false},
		{"virtual", "oneof=0.5", `0.5`, true},
		{"virtual", "max=100", `12345678901234567890123`, false},
		{"virtual", "required,gt=100", `12345678901234567890123`, true},
		{"any", "max=3", `"1234"`, false},
		{"any", "max=3", `3`, true},
		{"age", "max=5", `"abc"`, true},
		{"age", "min=5", `"abc"`, false},
		{"age", "min=0", `1e30`, true},
		{"profile", "max=1", `{"nickname":"a"}`, true},
		{"age", "required", `"0"`, true},
		{"password", "required", `0`, false},
	}
	for _, tt := range tests {
		t.Run(tt.field+" "+tt.rule+" "+tt.value, func(t *testing.T) {
			errs := typedErrors(t, gin.H{tt.field: tt.rule}, `{"`+tt.field+`":`+tt.value+`}`)
			assert.Equal(t, tt.valid, len(errs) == 0, "%v", errs)
		})
	}
}

// Types like sql.NullInt64 are sent as an object. A size rule has to look at the
// value in it and not at the number of its keys.
func TestValidateJudgesTheValueInAValuer(t *testing.T) {
	type model struct {
		Text   sql.NullString `json:"text"`
		Number sql.NullInt64  `json:"number"`
		Amount null.Int       `json:"amount"`
	}
	for body, valid := range map[string]bool{
		`{"text":{"String":"abcd","Valid":true}}`:         true,
		`{"text":{"String":"a","Valid":true,"x":1}}`:      false,
		`{"text":{"String":"abcdef","Valid":true,"x":1}}`: false,
		`{"number":{"Int64":10,"Valid":true}}`:            true,
		`{"number":{"Int64":99,"Valid":true}}`:            false,
		`{"amount":{"Int64":10,"Valid":true}}`:            true,
		`{"amount":{"Int64":99,"Valid":true}}`:            false,
		`{}`:                                              true,
	} {
		context, _ := newJSONTestContext(t, http.MethodPost, "/models", body)
		errs := Core[model](context).SetValidRules(gin.H{
			"text": "omitempty,min=3,max=5", "number": "omitempty,max=10", "amount": "omitempty,max=10",
		}).validate()
		assert.Equal(t, valid, len(errs) == 0, "%s: %v", body, errs)
	}
}

type typedSecret struct{ Plain *string }

// Value is for the database. It may change the value, and it may expect a value
// that a request did not set.
func (s typedSecret) Value() (driver.Value, error) { return "encrypted " + *s.Plain, nil }

func TestValidateDoesNotAskOtherTypesForTheirColumn(t *testing.T) {
	type model struct {
		Secret typedSecret `json:"secret"`
	}
	for _, body := range []string{`{"secret":{"Plain":null}}`, `{"secret":{"Plain":"abc"}}`} {
		context, _ := newJSONTestContext(t, http.MethodPost, "/models", body)
		assert.Empty(t, Core[model](context).SetValidRules(gin.H{"secret": "required,max=5"}).validate(), body)
	}
}
