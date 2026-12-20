package cosy

import (
	"math"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Content-Length is a claim of the client: it may size the buffer, but only up
// to what a request can cost before it has sent anything.
func TestReadBodyDoesNotTrustContentLength(t *testing.T) {
	const limit = 10 << 20
	for name, tt := range map[string]struct {
		declared, limit int64
	}{
		"overflowing":           {math.MaxInt64, limit},
		"overflowing, no limit": {math.MaxInt64, -1},
		"overflowing limit":     {math.MaxInt64, math.MaxInt64},
		"at the limit":          {limit, limit},
		"unknown":               {-1, limit},
		"too small":             {1, limit},
	} {
		t.Run(name, func(t *testing.T) {
			body, err := readBody(strings.NewReader(`{"a":1}`), tt.declared, tt.limit)
			require.NoError(t, err)
			assert.Equal(t, `{"a":1}`, string(body))
			assert.LessOrEqual(t, cap(body), 128<<10)
		})
	}
}

func TestReadBodyReadsLargeBodies(t *testing.T) {
	want := strings.Repeat("x", 1<<20)
	for _, declared := range []int64{int64(len(want)), -1, 10} {
		body, err := readBody(strings.NewReader(want), declared, 10<<20)
		require.NoError(t, err)
		assert.True(t, want == string(body), "declared %d", declared)
	}
}

func TestBindJSONPayloadSurvivesHugeContentLength(t *testing.T) {
	context, _ := newJSONTestContext(t, http.MethodPost, "/models", `{"name":"a"}`)
	context.Request.ContentLength = math.MaxInt64

	var payload map[string]any
	require.NoError(t, bindJSONPayload(context, &payload))
	assert.Equal(t, map[string]any{"name": "a"}, payload)
}
