package structcodec

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDecodeReportsALimitedNumberOfErrors(t *testing.T) {
	broken := make([]any, 10_000)
	fields := make(map[string]any, len(broken))
	for i := range broken {
		broken[i] = []any{}
		fields[strings.Repeat("k", i%50)+string(rune('a'+i%26))] = []any{}
	}

	for name, target := range map[string]any{
		"slice": &struct {
			Values []string `json:"values"`
		}{},
		"array": &struct {
			Values [10_000]string `json:"values"`
		}{},
		"nested": &struct {
			Values [][]string `json:"values"`
		}{},
		"nested, few each": &struct {
			Values [][]string `json:"values"`
		}{},
	} {
		t.Run(name, func(t *testing.T) {
			input := any(broken)
			switch name {
			case "nested":
				input = []any{broken, broken, broken}
			case "nested, few each":
				input = []any{broken[:15], broken[:15], broken[:15], broken[:15]}
			}
			err := Decode(map[string]any{"values": input}, target)
			require.Error(t, err)
			assert.Equal(t, maxDecodeErrors, strings.Count(err.Error(), "\n* "))
			assert.Contains(t, err.Error(), "'values[0]")
		})
	}

	t.Run("map", func(t *testing.T) {
		var target struct {
			Values map[string]string `json:"values"`
		}
		err := Decode(map[string]any{"values": fields}, &target)
		require.Error(t, err)
		assert.Equal(t, maxDecodeErrors, strings.Count(err.Error(), "\n* "))
	})
}

func TestDecodeErrorsDoNotRepeatTheInput(t *testing.T) {
	long := strings.Repeat("secret", 10_000)
	for name, input := range map[string]any{
		"array":  []any{[]any{long}},
		"object": map[string]any{"a": long},
		"string": long,
	} {
		t.Run(name, func(t *testing.T) {
			var target struct {
				Count int             `json:"count"`
				Inner struct{ A int } `json:"inner"`
			}
			err := Decode(map[string]any{"count": input}, &target)
			require.Error(t, err)
			assert.Less(t, len(err.Error()), 500)
			assert.Contains(t, err.Error(), "count")
		})
	}
}
