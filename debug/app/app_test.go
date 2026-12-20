package app

import (
	"regexp"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The UI builds its pages by joining HTML. What it shows comes from recorded
// requests, so whoever sent one chose it, down to the method. This finds values
// that are joined without esc().
func TestScript_EscapesRecordedValues(t *testing.T) {
	script, err := staticFS.ReadFile("js/app.js")
	require.NoError(t, err)

	unescaped := regexp.MustCompile(`\+ \(?(Fmt\.(method|latency)\(|((r|req|g|log)\.\w+|level(\.toLowerCase\(\))?)( \|\| [\w.]+)?\)? \+).*`)
	assert.Empty(t, unescaped.FindAllString(string(script), -1))
}

// Browsers ignore these headers in the document, handleStaticFiles sends them.
func TestIndex_HasNoHeadersWithoutEffect(t *testing.T) {
	index, err := staticFS.ReadFile("index.html")
	require.NoError(t, err)
	assert.NotContains(t, string(index), "http-equiv")
}
