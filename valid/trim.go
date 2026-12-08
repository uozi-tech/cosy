package valid

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// TrimText removes leading and trailing whitespace and invisible formatting
// characters from s. It is what the CRUD pipeline and BindAndValid apply to
// every incoming string by default, exported so code that ingests values
// through other channels (Excel imports, message queues, query keys) can
// normalize them the same way before writing or matching them.
//
// Trimmed at either edge:
//   - Unicode whitespace (unicode.IsSpace): ASCII space and controls \t \n \v
//     \f \r, U+0085, NBSP U+00A0, U+1680, U+2000–U+200A, U+2028, U+2029,
//     U+202F, U+205F and the ideographic space U+3000;
//   - U+00AD soft hyphen, U+180E Mongolian vowel separator, U+200B zero width
//     space, U+200C ZWNJ, U+200D ZWJ, U+2060 word joiner and U+FEFF BOM.
//
// Characters inside the string are never touched: a ZWJ between two emoji or
// a ZWNJ inside a Persian word is meaningful there. Bidi marks and tag
// characters are left alone at the edges too, since a flag emoji ends with
// U+E007F and RTL text may legitimately start with a direction mark.
func TrimText(s string) string {
	if s == "" {
		return s
	}
	// Fast path: printable ASCII at both ends, which is nearly every value.
	if first, last := s[0], s[len(s)-1]; first > ' ' && first < utf8.RuneSelf && last > ' ' && last < utf8.RuneSelf {
		return s
	}
	return strings.TrimFunc(s, IsTrimmable)
}

// IsTrimmable reports whether TrimText removes r at the edges of a string.
func IsTrimmable(r rune) bool {
	switch r {
	case 0x00AD, 0x180E, 0x200B, 0x200C, 0x200D, 0x2060, 0xFEFF:
		return true
	}
	return unicode.IsSpace(r)
}
