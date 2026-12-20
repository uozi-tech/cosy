package cosy

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCustomStopsWhenValidationFails(t *testing.T) {
	for name, body := range map[string]string{
		"rule violated":  `{"name":"","is_admin":true}`,
		"malformed body": `{"name":`,
	} {
		t.Run(name, func(t *testing.T) {
			context, recorder := newJSONTestContext(t, http.MethodPost, "/models", body)
			core := Core[validationContractModel](context).SetValidRules(gin.H{"name": "required"})

			called := false
			core.ExecutedHook(func(*Ctx[validationContractModel]) { called = true }).
				Custom(func(ctx *Ctx[validationContractModel]) {
					called = true
					ctx.JSON(http.StatusOK, gin.H{"message": "ok"})
				})

			assert.False(t, called, "the callback must not see data that failed validation")
			assert.Equal(t, http.StatusNotAcceptable, recorder.Code)
			var response ValidateError
			require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &response), "exactly one JSON document")
			assert.NotContains(t, core.Payload, "is_admin")
			assert.False(t, core.Model.IsAdmin)
		})
	}
}

func TestCustomRunsWithValidatedPayload(t *testing.T) {
	context, recorder := newJSONTestContext(t, http.MethodPost, "/models", `{"name":"allowed","is_admin":true}`)

	Core[validationContractModel](context).SetValidRules(gin.H{"name": "required"}).
		Custom(func(ctx *Ctx[validationContractModel]) {
			assert.Equal(t, map[string]any{"name": "allowed"}, ctx.Payload)
			assert.Equal(t, validationContractModel{Name: "allowed"}, ctx.Model)
			ctx.JSON(http.StatusOK, gin.H{"message": "ok"})
		})

	assert.Equal(t, http.StatusOK, recorder.Code)
}
