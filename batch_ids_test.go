package cosy

import (
	"encoding/json"
	"net/http"
	"runtime"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestValidateBatchUpdateChecksIDs(t *testing.T) {
	for name, tt := range map[string]struct {
		ids   string
		valid bool
	}{
		"strings":           {`["1","2"]`, true},
		"numbers":           {`[1,2]`, true},
		"empty":             {`[]`, true},
		"null":              {`null`, true},
		"a single id":       {`"1"`, true},
		"a single number":   {`1`, true},
		"nested array":      {`["1",[]]`, false},
		"nested object":     {`["1",{}]`, false},
		"object":            {`{"a":1}`, false},
		"boolean":           {`[true]`, false},
		"null in the array": {`["1",null]`, false},
		"as many as a statement can bind": {
			`[1` + strings.Repeat(",1", 64999) + `]`, true},
		"more than a statement can bind": {
			`[1` + strings.Repeat(",1", 65000) + `]`, false},
	} {
		t.Run(name, func(t *testing.T) {
			context, _ := newJSONTestContext(t, http.MethodPut, "/models", `{"ids":`+tt.ids+`,"data":{"name":"x"}}`)
			errs := validateBatchUpdate(Core[validationContractModel](context).SetValidRules(gin.H{"name": "required"}))
			if tt.valid {
				assert.Empty(t, errs)
			} else {
				assert.Contains(t, errs, "ids")
			}
		})
	}
}

// Three million ids that cannot be decoded used to grow the heap by almost
// 2 GiB, because each one was reported.
func TestBatchModifyRejectsBrokenIDsCheaply(t *testing.T) {
	context, recorder := newJSONTestContext(t, http.MethodPut, "/models",
		`{"ids":[[]`+strings.Repeat(",[]", 1_000_000)+`],"data":{"name":"x"}}`)

	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	Core[validationContractModel](context).SetValidRules(gin.H{"name": "required"}).BatchModify()
	runtime.ReadMemStats(&after)

	assert.Equal(t, http.StatusNotAcceptable, recorder.Code)
	assert.Less(t, recorder.Body.Len(), 1024)
	assert.Less(t, after.TotalAlloc-before.TotalAlloc, uint64(200<<20))
}

func TestBatchDestroyAndRecoverLimitIDs(t *testing.T) {
	body := `{"ids":["1"` + strings.Repeat(`,"1"`, 65000) + `]}`
	for name, run := range map[string]func(*Ctx[validationContractModel]){
		"destroy": (*Ctx[validationContractModel]).BatchDestroy,
		"recover": (*Ctx[validationContractModel]).BatchRecover,
	} {
		t.Run(name, func(t *testing.T) {
			context, recorder := newJSONTestContext(t, http.MethodDelete, "/models", body)
			reached := false
			core := Core[validationContractModel](context).PrepareHook(func(ctx *Ctx[validationContractModel]) {
				reached = true
				ctx.Abort()
			})
			run(core)

			assert.False(t, reached)
			assert.Equal(t, http.StatusNotAcceptable, recorder.Code)
			var response ValidateError
			require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &response))
			assert.Contains(t, response.Errors, "ids")
		})
	}
}
