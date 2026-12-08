package valid

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestTrimText(t *testing.T) {
	cases := map[string]struct{ in, want string }{
		"empty":                 {"", ""},
		"clean ascii":           {"000013907978", "000013907978"},
		"trailing BOM":          {"000013907978\ufeff", "000013907978"},
		"trailing space":        {"G685169117 ", "G685169117"},
		"leading tab newline":   {"\t\r\nabc", "abc"},
		"nbsp and ideographic":  {"\u00a0abc\u3000", "abc"},
		"zero width at edges":   {"\u200babc\u200d\u2060", "abc"},
		"soft hyphen":           {"\u00adabc\u00ad", "abc"},
		"only invisible":        {" \ufeff\u200b ", ""},
		"inner space kept":      {" a b ", "a b"},
		"inner ZWJ kept":        {"👨\u200d👩\u200d👧", "👨\u200d👩\u200d👧"},
		"inner BOM kept":        {"a\ufeffb", "a\ufeffb"},
		"flag tag chars kept":   {"🏴\U000E0067\U000E0062\U000E0065\U000E006E\U000E0067\U000E007F", "🏴\U000E0067\U000E0062\U000E0065\U000E006E\U000E0067\U000E007F"},
		"leading RLM kept":      {"\u200fשלום", "\u200fשלום"},
		"non-ascii edges clean": {"本地", "本地"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, tc.want, TrimText(tc.in))
		})
	}
}

func BenchmarkTrimTextClean(b *testing.B) {
	for b.Loop() {
		_ = TrimText("000013907978")
	}
}
