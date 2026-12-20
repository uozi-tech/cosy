package structcodec

import (
	"encoding/json"
	"math"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A number that does not fit the field is an error: cut down to the width of
// the field it would be another number than the one the rules have checked.
func TestDecodeRejectsNumbersOutOfRange(t *testing.T) {
	tests := []struct {
		name   string
		input  any
		target any
		want   string
	}{
		{"float64 to int8", float64(128), new(int8), "as int"},
		{"float64 to int8, negative", float64(-129), new(int8), "as int"},
		{"float64 to int32", float64(1 << 31), new(int32), "as int"},
		{"float64 to int64", float64(1 << 63), new(int64), "as int"},
		{"huge float64 to int64", 1e300, new(int64), "as int"},
		{"NaN to int64", math.NaN(), new(int64), "as int"},
		{"infinity to int64", math.Inf(1), new(int64), "as int"},
		{"int to int8", 128, new(int8), "as int"},
		{"int64 to int16", int64(-40000), new(int16), "as int"},
		{"uint64 to int64", uint64(math.MaxUint64), new(int64), "as int"},
		{"uint8 to int8", uint8(200), new(int8), "as int"},
		{"string to int8", "128", new(int8), "as int"},
		{"float64 to uint8", float64(256), new(uint8), "as uint"},
		{"negative float64 to uint64", float64(-5), new(uint64), "as uint"},
		{"float64 to uint64", float64(1 << 63 * 2), new(uint64), "as uint"},
		{"NaN to uint64", math.NaN(), new(uint64), "as uint"},
		{"negative int to uint64", -1, new(uint64), "as uint"},
		{"int64 to uint8", int64(256), new(uint8), "as uint"},
		{"uint64 to uint32", uint64(1 << 32), new(uint32), "as uint"},
		{"string to uint8", "256", new(uint8), "as uint"},
		{"float64 to float32", 1e300, new(float32), "as float"},
		{"string to float64", "1e999", new(float64), "as float"},
		{"integer text to int64", json.Number("18446744073709551616"), new(int64), "as int"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Through a struct field (compiled) and on its own (reflective)
			typ := reflect.StructOf([]reflect.StructField{{
				Name: "Value", Type: reflect.TypeOf(tt.target).Elem(), Tag: `json:"value"`,
			}})
			holder := reflect.New(typ)
			err := Decode(map[string]any{"value": tt.input}, holder.Interface())
			require.Error(t, err)
			assert.True(t, strings.HasPrefix(err.Error(), "1 error(s) decoding:\n\n* cannot parse 'value' "+tt.want+": "), err.Error())
			assert.Contains(t, err.Error(), "value out of range")
			assert.True(t, holder.Elem().IsZero())

			err = Decode(tt.input, tt.target)
			require.Error(t, err)
			assert.True(t, strings.HasPrefix(err.Error(), "cannot parse '' "+tt.want+": "), err.Error())
		})
	}
}

func TestDecodeKeepsNumbersAtTheEdgeOfTheRange(t *testing.T) {
	var got struct {
		I8Max, I8Min, I8Cut int8
		I64                 int64
		U8                  uint8
		U8Cut               uint8
		U64                 uint64
		F32                 float32
		Infinite            float64
		Max, Min            int64
	}
	require.NoError(t, Decode(map[string]any{
		"i8max": float64(127), "i8min": float64(-128), "i8cut": -128.9,
		"i64":   int64(9007199254740993),
		"u8":    float64(255),
		"u8cut": -0.5,
		"u64":   uint64(math.MaxUint64),
		"f32":   0.1,
		// Not from JSON, but from code that decodes its own values
		"infinite": math.Inf(1),
		"max":      uint64(math.MaxInt64), "min": float64(math.MinInt64),
	}, &got))
	assert.Equal(t, int8(127), got.I8Max)
	assert.Equal(t, int8(-128), got.I8Min)
	assert.Equal(t, int8(-128), got.I8Cut, "a fraction is cut off, as before")
	assert.Equal(t, int64(9007199254740993), got.I64)
	assert.Equal(t, uint8(255), got.U8)
	assert.Zero(t, got.U8Cut)
	assert.Equal(t, uint64(math.MaxUint64), got.U64)
	assert.Equal(t, float32(0.1), got.F32)
	assert.True(t, math.IsInf(got.Infinite, 1))
	assert.Equal(t, int64(math.MaxInt64), got.Max)
	assert.Equal(t, int64(math.MinInt64), got.Min)
}

// Milliseconds were multiplied into nanoseconds, which wraps around in the
// year 2262.
func TestDecodeTimeFromMilliseconds(t *testing.T) {
	type target struct {
		At  time.Time  `json:"at"`
		Ptr *time.Time `json:"ptr"`
	}
	for _, input := range []any{float64(32503680000000), int64(32503680000000)} {
		var got target
		require.NoError(t, Decode(map[string]any{"at": input, "ptr": input}, &got))
		assert.Equal(t, 3000, got.At.UTC().Year())
		require.NotNil(t, got.Ptr)
		assert.Equal(t, 3000, got.Ptr.UTC().Year())
	}
	// Nanoseconds sent by mistake, and more than fits at all: such a time
	// cannot be written back as JSON.
	for _, input := range []any{float64(1704164645123456789), int64(math.MinInt64), 1e300, math.NaN()} {
		var got target
		err := Decode(map[string]any{"at": input, "ptr": input}, &got)
		require.Error(t, err, "%v", input)
		assert.Contains(t, err.Error(), "* error decoding 'at': ")
		assert.Contains(t, err.Error(), "* error decoding 'ptr': ")
		assert.Zero(t, got)
	}
}

func TestDecodeExactIntegersIntoOtherTypes(t *testing.T) {
	var got struct {
		Text    string
		Long    string
		Amount  decimal.Decimal
		Total   decimal.Decimal
		Longer  decimal.Decimal
		Any     any
		Ratio   float64
		Enabled bool
	}
	require.NoError(t, Decode(map[string]any{
		"text":    int64(9007199254740993),
		"long":    json.Number("12345678901234567890123"),
		"amount":  int64(-9007199254740993),
		"total":   uint64(math.MaxUint64),
		"longer":  json.Number("12345678901234567890123"),
		"any":     int64(9007199254740993),
		"ratio":   json.Number("12345678901234567890123"),
		"enabled": int64(9007199254740993),
	}, &got))
	assert.Equal(t, "9007199254740993", got.Text)
	assert.Equal(t, "12345678901234567890123", got.Long)
	assert.Equal(t, "-9007199254740993", got.Amount.String())
	assert.Equal(t, "18446744073709551615", got.Total.String())
	assert.Equal(t, "12345678901234567890123", got.Longer.String())
	assert.Equal(t, int64(9007199254740993), got.Any)
	assert.Equal(t, 1.2345678901234568e22, got.Ratio)
	assert.True(t, got.Enabled)
}

type hiddenFields struct {
	Secret string `json:"-"`
	Dash   string `json:"-,"`
}

type hiddenBase struct {
	Owner string `json:"owner"`
	Token string `json:"-"`
}

type hiddenModel struct {
	hiddenBase `json:"-"`
	Nested     hiddenFields `json:"nested"`
	Secret     string       `json:"-"`
	Name       string       `json:"name"`
}

// encoding/json knows no key for a field tagged json:"-"; "-" is not one.
func TestDecodeNeverWritesHiddenFields(t *testing.T) {
	var got hiddenModel
	require.NoError(t, Decode(map[string]any{
		"-":      "secret",
		"owner":  "somebody",
		"name":   "visible",
		"nested": map[string]any{"-": "dash"},
	}, &got))
	assert.Equal(t, hiddenModel{
		hiddenBase: hiddenBase{Owner: "somebody"},
		Name:       "visible",
		Nested:     hiddenFields{Dash: "dash"},
	}, got)
}

// The errors end up in logs and answers, and what was sent may be a password.
func TestDecodeErrorsDoNotQuoteTheValue(t *testing.T) {
	const secret = "Zq8-canary"
	var got struct {
		Password string          `json:"password"`
		Port     int             `json:"port"`
		Size     uint            `json:"size"`
		Ratio    float64         `json:"ratio"`
		Enabled  bool            `json:"enabled"`
		When     time.Time       `json:"when"`
		Until    *time.Time      `json:"until"`
		Price    decimal.Decimal `json:"price"`
		Keys     map[int]string  `json:"keys"`
	}
	err := Decode(map[string]any{
		"password": []any{secret}, "port": secret, "size": secret, "ratio": secret, "enabled": secret,
		"when": secret, "until": secret, "price": secret,
	}, &got)
	require.Error(t, err)
	assert.NotContains(t, err.Error(), secret)
	for _, want := range []string{
		"8 error(s) decoding:\n\n* ",
		"* 'password' expected type 'string', got unconvertible type '[]interface {}'",
		"* cannot parse 'port' as int: ",
		"* cannot parse 'size' as uint: ",
		"* cannot parse 'ratio' as float: ",
		"* cannot parse 'enabled' as bool: ",
		"* error decoding 'when': ",
		"* error decoding 'until': ",
		"* error decoding 'price': ",
	} {
		assert.Contains(t, err.Error(), want)
	}
}

// strconv reads these, but no rule can compare them and JSON cannot write them.
func TestDecodeRejectsTextThatIsNoFiniteNumber(t *testing.T) {
	for _, text := range []string{"NaN", "nan", "Inf", "+Inf", "-Inf", "infinity", "1e999", "-1e999"} {
		var got struct {
			Double float64
			Single *float32
		}
		err := Decode(map[string]any{"double": text, "single": text}, &got)
		require.Error(t, err, text)
		assert.Contains(t, err.Error(), "* cannot parse 'Double' as float: ")
		assert.Contains(t, err.Error(), "* cannot parse 'Single' as float: ")
		assert.Zero(t, got)
	}
	var single float32
	for _, input := range []any{"1e39", "-3.5e38", json.Number("1" + strings.Repeat("0", 40))} {
		assert.ErrorContains(t, Decode(input, &single), "value out of range")
	}
	require.NoError(t, Decode("3.4e38", &single))
	assert.Equal(t, float32(3.4e38), single)
}

func TestDecodeErrorsDoNotQuoteMapKeys(t *testing.T) {
	const secret = "Zq8-canary"
	var got struct {
		Counts  map[string]int
		Numbers map[int]string
		Nested  map[string]struct{ Port int }
	}
	err := Decode(map[string]any{
		"counts":  map[string]any{secret: "x"},
		"numbers": map[string]any{secret: "x"},
		"nested":  map[string]any{secret: map[string]any{"port": "x"}},
	}, &got)
	require.Error(t, err)
	assert.NotContains(t, err.Error(), secret)
	assert.Contains(t, err.Error(), "* cannot parse 'Counts[*]' as int: ")
	assert.Contains(t, err.Error(), "* cannot parse 'Numbers[*]' as int: ")
	assert.Contains(t, err.Error(), "* cannot parse 'Nested[*].Port' as int: ")
}
