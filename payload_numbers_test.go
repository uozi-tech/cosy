package cosy

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/uozi-tech/cosy/settings"
)

type numbersModel struct {
	ID      uint64          `json:"id"`
	Code    string          `json:"code"`
	Account int64           `json:"account"`
	Amount  decimal.Decimal `json:"amount"`
	Level   uint8           `json:"level"`
	Extra   any             `json:"extra"`
}

var numbersRules = gin.H{
	"code": "omitempty", "account": "omitempty", "amount": "omitempty", "level": "omitempty", "extra": "omitempty",
}

func withRunMode(t *testing.T, mode string) {
	t.Helper()
	previous := settings.ServerSettings.RunMode
	settings.ServerSettings.RunMode = mode
	t.Cleanup(func() { settings.ServerSettings.RunMode = previous })
}

func TestPayloadKeepsLargeIntegersExact(t *testing.T) {
	body := `{
		"code": 12345678901234567890123,
		"account": -9007199254740993,
		"amount": 18446744073709551615,
		"extra": {"list": [9223372036854775807, 1.5, "9007199254740993"], "text": "9007199254740993"}
	}`
	context, _ := newJSONTestContext(t, http.MethodPost, "/models", body)
	core := Core[numbersModel](context).SetValidRules(numbersRules)

	core.Custom(func(ctx *Ctx[numbersModel]) {
		assert.Equal(t, map[string]any{
			"code":    json.Number("12345678901234567890123"),
			"account": int64(-9007199254740993),
			"amount":  uint64(18446744073709551615),
			"extra": map[string]any{
				"list": []any{int64(9223372036854775807), 1.5, "9007199254740993"},
				"text": "9007199254740993",
			},
		}, ctx.Payload)
		assert.Equal(t, "12345678901234567890123", ctx.Model.Code)
		assert.Equal(t, int64(-9007199254740993), ctx.Model.Account)
		assert.Equal(t, "18446744073709551615", ctx.Model.Amount.String())
		encoded, err := json.Marshal(ctx.Model.Extra)
		require.NoError(t, err)
		assert.JSONEq(t, `{"list":[9223372036854775807,1.5,"9007199254740993"],"text":"9007199254740993"}`, string(encoded))
		assert.Contains(t, string(encoded), "9223372036854775807")
		ctx.Status(http.StatusNoContent)
	})
	assert.Equal(t, http.StatusNoContent, context.Writer.Status())
}

// Hooks assert the type: payload["count"].(float64)
func TestPayloadHoldsFloat64ForOrdinaryNumbers(t *testing.T) {
	// The long string makes the exact decoder take over
	for _, long := range []string{`"short"`, `"1234567890123456789"`, `9007199254740993`} {
		for number, want := range map[string]float64{
			"0": 0, "-0": 0, "1": 1, "-7": -7, "1.25": 1.25, "1e3": 1000, "1E20": 1e20,
			"9007199254740992": 1 << 53, "-9007199254740992": -1 << 53,
			"0.1234567890123456789":  0.1234567890123456789,
			"12345678901234567890.5": 12345678901234567890.5,
		} {
			var payload map[string]any
			require.NoError(t, decodePayload([]byte(`{"long":`+long+`,"number":`+number+`}`), &payload))
			assert.Equal(t, want, payload["number"], "%s next to %s", number, long)
		}
	}
}

func TestDecodePayloadKeepsTheContractOfDecodeJSON(t *testing.T) {
	for name, body := range map[string]string{
		"duplicate key":  `{"n":12345678901234567,"a":1,"a":2}`,
		"invalid utf-8":  "{\"n\":12345678901234567,\"a\":\"\xff\"}",
		"trailing data":  `{"n":12345678901234567} x`,
		"cut off":        `{"n":12345678901234567`,
		"float overflow": `{"n":12345678901234567,"a":1e309}`,
		"not an object":  `[12345678901234567]`,
	} {
		t.Run(name, func(t *testing.T) {
			var payload, plain map[string]any
			err := decodePayload([]byte(body), &payload)
			require.Error(t, err)
			assert.Equal(t, decodeJSON([]byte(body), &plain), err)
		})
	}
	var payload map[string]any
	require.NoError(t, decodePayload([]byte(`null`), &payload))
	assert.Nil(t, payload)
}

func TestValidateBatchUpdateKeepsLargeIDsExact(t *testing.T) {
	context, _ := newJSONTestContext(t, http.MethodPut, "/models",
		`{"ids":[9007199254740993,18446744073709551615,"7",8],"data":{"account":9007199254740993}}`)
	core := Core[numbersModel](context).SetValidRules(numbersRules)
	require.Empty(t, validateBatchUpdate(core))
	assert.Equal(t, []any{int64(9007199254740993), uint64(18446744073709551615), "7", float64(8)}, core.Payload["ids"])
	assert.Equal(t, map[string]any{"account": int64(9007199254740993)}, core.Payload["data"])
}

// A payload that does not fit the model is the client's mistake.
func TestDecodeErrorsAreClientErrors(t *testing.T) {
	for name, body := range map[string]string{
		"text for a number": `{"account":"secret"}`,
		"list for a string": `{"code":["secret"]}`,
		"out of range":      `{"level":256}`,
		"exact and too big": `{"account":9223372036854775808}`,
	} {
		for _, mode := range []string{gin.DebugMode, gin.ReleaseMode} {
			t.Run(name+"/"+mode, func(t *testing.T) {
				withRunMode(t, mode)
				for action, run := range map[string]func(core *Ctx[numbersModel]){
					body: func(core *Ctx[numbersModel]) {
						core.Custom(func(*Ctx[numbersModel]) { t.Error("the callback must not run") })
					},
					`{"ids":["1"],"data":` + body + `}`: (*Ctx[numbersModel]).BatchModify,
				} {
					context, recorder := newJSONTestContext(t, http.MethodPost, "/models", action)
					run(Core[numbersModel](context).SetValidRules(numbersRules))
					assert.Equal(t, http.StatusBadRequest, recorder.Code, action)
					var response map[string]any
					require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &response))
					assert.Len(t, response, 2)
					assert.EqualValues(t, http.StatusBadRequest, response["code"])
					assert.Regexp(t, `^1 error\(s\) decoding:\n\n\* `, response["message"])
					assert.NotContains(t, response["message"], "secret")
				}
			})
		}
	}
}

func TestMayHoldLargeInteger(t *testing.T) {
	for offset := range 40 {
		prefix := strings.Repeat("x", offset)
		for length := range 40 {
			for _, suffix := range []string{"", "y", "y1", strings.Repeat("y", 20)} {
				raw := prefix + strings.Repeat("7", length) + suffix
				assert.Equal(t, length >= 16, mayHoldLargeInteger([]byte(raw)), raw)
			}
		}
	}
}

func BenchmarkPipelineJSONToMapExact(b *testing.B) {
	body := bytes.Replace(benchPayloadBody, []byte(`"age": 20`), []byte(`"age": 9007199254740993`), 1)
	b.ReportAllocs()
	for b.Loop() {
		m := make(map[string]any)
		if err := decodePayload(body, &m); err != nil {
			b.Fatal(err)
		}
	}
}
