package logger

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
)

const (
	maskedValue = "[REDACTED]"
	// maskedParam is maskedValue in a query string or a form body.
	maskedParam = "%5BREDACTED%5D"
	// maxMaskDepth is how many layers of encoding are looked through, such as
	// a URL in a form field or JSON in a JSON string.
	maxMaskDepth = 4
)

// AuditMaskRules says what AuditMiddleware hides in a record. Names are
// compared without regard to case, hyphens and underscores.
type AuditMaskRules struct {
	// Headers are request and response headers that are always masked.
	Headers []string
	// Contains masks every header, query parameter, form field and JSON field
	// whose name contains one of these.
	Contains []string
	// Exclude are full names Contains does not apply to, such as max_tokens.
	Exclude []string
	// BodyTypes are media types, such as text/plain or text/*, whose bodies are
	// recorded next to JSON and URL-encoded forms. Only JSON fields, quoted
	// arguments and name=value pairs are found in them: a <password> element or
	// a YAML line stays readable.
	BodyTypes []string
}

// DefaultAuditMaskRules returns a copy of the rules in effect until
// SetAuditMaskRules is called, for a project to extend.
func DefaultAuditMaskRules() AuditMaskRules {
	return AuditMaskRules{
		Headers: []string{"Authorization", "Proxy-Authorization", "Cookie", "Set-Cookie", "Sec-WebSocket-Protocol"},
		Contains: []string{
			"password", "passwd", "pwd", "token", "secret", "credential",
			"authorization", "api_key", "private_key", "jwt",
		},
	}
}

// SetAuditMaskRules replaces the rules; empty rules mask nothing. Call it
// before the server starts.
func SetAuditMaskRules(rules AuditMaskRules) {
	currentAuditMask.Store(newAuditMask(rules))
}

var currentAuditMask atomic.Pointer[auditMask]

func init() {
	SetAuditMaskRules(DefaultAuditMaskRules())
}

type auditMask struct {
	headers, contains, exclude, bodyTypes []string
}

func newAuditMask(rules AuditMaskRules) *auditMask {
	normalized := func(names []string) []string {
		var out []string
		for _, name := range names {
			if name = normalizeName(name); name != "" {
				out = append(out, name)
			}
		}
		return out
	}
	m := &auditMask{
		headers:  normalized(rules.Headers),
		contains: normalized(rules.Contains),
		exclude:  normalized(rules.Exclude),
	}
	for _, mediaType := range rules.BodyTypes {
		m.bodyTypes = append(m.bodyTypes, strings.ToLower(strings.TrimSpace(mediaType)))
	}
	return m
}

var nameSeparators = strings.NewReplacer("-", "", "_", "")

func normalizeName(name string) string {
	return nameSeparators.Replace(strings.ToLower(strings.TrimSpace(name)))
}

func (m *auditMask) hides(name string) bool {
	name = normalizeName(name)
	return !slices.Contains(m.exclude, name) &&
		slices.ContainsFunc(m.contains, func(part string) bool { return strings.Contains(name, part) })
}

// header returns h as JSON.
func (m *auditMask) header(h http.Header) string {
	masked := make(http.Header, len(h))
	for name, values := range h {
		hide := slices.Contains(m.headers, normalizeName(name)) || m.hides(name)
		for _, value := range values {
			if hide {
				value = maskedValue
			} else {
				value = m.text(value, 0)
			}
			masked[name] = append(masked[name], value)
		}
	}
	out, _ := json.Marshal(masked)
	return string(out)
}

func (m *auditMask) url(s string) string {
	path, query, found := strings.Cut(s, "?")
	if !found {
		return s
	}
	return path + "?" + m.form(query, 0)
}

const formType = "application/x-www-form-urlencoded"

func isJSONType(mediaType string) bool {
	return mediaType == "application/json" || mediaType == "text/json" || strings.HasSuffix(mediaType, "+json")
}

// isMaskable reports whether bodies of the media type can be masked reliably.
func isMaskable(mediaType string) bool {
	return mediaType == formType || isJSONType(mediaType)
}

// body masks a body of the given media type, which is empty when the body has
// none. It refuses a body it cannot read reliably, whatever its type claims.
func (m *auditMask) body(s, mediaType string) (masked string, ok bool) {
	start := strings.TrimSpace(s)
	isDocument := strings.HasPrefix(start, "{") || strings.HasPrefix(start, "[")
	switch {
	// curl sends JSON as a form by default.
	case (isJSONType(mediaType) || isDocument && (mediaType == "" || mediaType == formType)) && isJSON(s):
		return m.json(s, 0), true
	case mediaType == formType && isForm(s):
		return m.form(s, 0), true
	case mediaType != "" && slices.ContainsFunc(m.bodyTypes, func(pattern string) bool {
		matched, _ := path.Match(pattern, mediaType)
		return matched
	}):
		return m.text(s, 0), true
	}
	return "", false
}

// isJSON reports whether s is JSON, cut off at the end or not.
func isJSON(s string) bool {
	dec := json.NewDecoder(strings.NewReader(s))
	for {
		if _, err := dec.Token(); err != nil {
			return err == io.EOF || errors.Is(err, io.ErrUnexpectedEOF)
		}
	}
}

// isForm reports whether s consists of name=value pairs. The last one may
// be cut off.
func isForm(s string) bool {
	if strings.ContainsAny(s, "\r\n") {
		return false
	}
	pairs := strings.Split(s, "&")
	for i, pair := range pairs {
		name, _, found := strings.Cut(pair, "=")
		if strings.ContainsAny(name, " \t\"'<>{}:") || !found && pair != "" && (i == 0 || i < len(pairs)-1) {
			return false
		}
	}
	return true
}

// form masks a string that is a query or a form as a whole, where a value
// goes on until the next &.
func (m *auditMask) form(s string, depth int) string {
	pairs := strings.Split(s, "&")
	for i, pair := range pairs {
		name, value, found := strings.Cut(pair, "=")
		if !found {
			continue
		}
		if m.hides(unescape(name)) {
			value = maskedParam
		} else {
			value = m.escaped(value, depth)
		}
		pairs[i] = name + "=" + value
	}
	return strings.Join(pairs, "&")
}

// text masks what it finds in s, be it JSON or any other text.
func (m *auditMask) text(s string, depth int) string {
	if depth > maxMaskDepth {
		return s
	}
	if start := strings.TrimSpace(s); start != "" && strings.IndexByte(`{["`, start[0]) >= 0 && isJSON(s) {
		return m.json(s, depth)
	}
	return m.pairs(s, depth)
}

// escaped masks inside a percent-encoded value.
func (m *auditMask) escaped(value string, depth int) string {
	decoded := unescape(value)
	if masked := m.text(decoded, depth+1); masked != decoded {
		return url.QueryEscape(masked)
	}
	return value
}

// unescape is url.QueryUnescape that leaves broken escapes as they are instead
// of giving up.
func unescape(s string) string {
	if !strings.ContainsAny(s, "%+") {
		return s
	}
	var out strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '%' && i+2 < len(s) {
			if b, err := strconv.ParseUint(s[i+1:i+3], 16, 8); err == nil {
				out.WriteByte(byte(b))
				i += 2
				continue
			}
		}
		if s[i] == '+' {
			out.WriteByte(' ')
		} else {
			out.WriteByte(s[i])
		}
	}
	return out.String()
}

// pairs masks the values in text of any kind: name=value as in URLs and
// attributes, name: "value" as in GraphQL, and "name": value as in JSON. After
// a colon an unquoted name needs a quoted value, a list or an object, because
// prose has colons too.
func (m *auditMask) pairs(s string, depth int) string {
	const valueEnds = " \t\r\n&\"'<>\\"
	var out strings.Builder
	done, pos, runEnd := 0, 0, 0
	for {
		i := strings.IndexAny(s[pos:], "=:")
		if i < 0 {
			break
		}
		name, quotedName := nameBefore(s[pos : pos+i])
		isParam := s[pos+i] == '='
		pos += i + 1
		value := pos + len(s[pos:]) - len(strings.TrimLeft(s[pos:], " \t"))

		if !m.hides(unescape(name)) {
			// Anything encoded up to the next delimiter is looked into once.
			if !isParam || pos < runEnd {
				continue
			}
			runEnd = indexAnyFrom(s, pos, valueEnds)
			if depth < maxMaskDepth && strings.Contains(s[pos:runEnd], "%") {
				out.WriteString(s[done:pos])
				out.WriteString(m.escaped(s[pos:runEnd], depth))
				done, pos = runEnd, runEnd
			}
			continue
		}

		var masked string
		end := value
		quote, isQuoted := openingQuote(s, value)
		switch {
		case isQuoted:
			masked = quote + maskedValue + quote
			end = quotedValueEnd(s, value)
		case value < len(s) && (s[value] == '[' || s[value] == '{' || !isParam && quotedName):
			masked = `"` + maskedValue + `"`
			end = valueEnd(s, value)
		case isParam:
			masked = maskedParam
			end = indexAnyFrom(s, value, valueEnds)
		default:
			continue
		}
		out.WriteString(s[done:value])
		out.WriteString(masked)
		done, pos = end, end
	}
	return out.String() + s[done:]
}

func indexAnyFrom(s string, from int, chars string) int {
	if i := strings.IndexAny(s[from:], chars); i >= 0 {
		return from + i
	}
	return len(s)
}

// nameBefore returns the name s ends with, which may be in quotes.
func nameBefore(s string) (name string, quoted bool) {
	s = strings.TrimRight(s, " \t\r\n")
	name = strings.TrimRight(s, `"'\`)
	ends := " \t\r\n&\"'<>\\?#;,(){}"
	if quoted = len(name) < len(s); quoted {
		ends = `"'`
	}
	return name[strings.LastIndexAny(name, ends)+1:], quoted
}

// json masks a string for which isJSON is true.
func (m *auditMask) json(s string, depth int) string {
	var out strings.Builder
	for pos := 0; pos < len(s); {
		i := strings.IndexByte(s[pos:], '"')
		if i < 0 {
			out.WriteString(s[pos:])
			break
		}
		start := pos + i
		end, closed := quotedEnd(s, start)
		colon := skipSpace(s, end)
		if colon == len(s) || s[colon] != ':' {
			out.WriteString(s[pos:start])
			out.WriteString(m.quoted(s[start:end], closed, depth))
			pos = end
			continue
		}
		value := skipSpace(s, colon+1)
		out.WriteString(s[pos:value])
		pos = value
		if name, _ := unquote(s[start:end]); value < len(s) && m.hides(name) {
			out.WriteString(`"` + maskedValue + `"`)
			pos = valueEnd(s, value)
		}
	}
	return out.String()
}

// quoted masks inside the JSON string s, which lacks its closing quote when
// the text was cut there.
func (m *auditMask) quoted(s string, closed bool, depth int) string {
	// Without one of these a string holds no pair and no JSON.
	if depth >= maxMaskDepth || !strings.ContainsAny(s, `\='`) {
		return s
	}
	whole := s
	if !closed {
		whole += `"`
	}
	decoded, ok := unquote(whole)
	// The cut may have gone through an escape, the longest being \uXXXX.
	for cut := 1; !ok && !closed && cut < min(6, len(s)); cut++ {
		decoded, ok = unquote(s[:len(s)-cut] + `"`)
	}
	masked := decoded
	if ok {
		masked = m.text(decoded, depth+1)
	}
	if masked == decoded {
		return s
	}

	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(masked)
	result := strings.TrimSuffix(out.String(), "\n")
	if !closed {
		result = strings.TrimSuffix(result, `"`)
	}
	return result
}

func unquote(s string) (decoded string, ok bool) {
	err := json.Unmarshal([]byte(s), &decoded)
	return decoded, err == nil
}

func skipSpace(s string, i int) int {
	for i < len(s) && strings.IndexByte(" \t\r\n", s[i]) >= 0 {
		i++
	}
	return i
}

// openingQuote returns the quote at s[i] with the backslashes before it, which
// it has in text that was taken out of a string.
func openingQuote(s string, i int) (quote string, ok bool) {
	for end := i; end < len(s); end++ {
		switch s[end] {
		case '\\':
		case '"', '\'':
			return s[i : end+1], true
		default:
			return "", false
		}
	}
	return "", false
}

// quotedValueEnd is quotedEnd for a value, which can be a GraphQL block string.
func quotedValueEnd(s string, i int) int {
	const block = `"""`
	if strings.HasPrefix(s[i:], block) {
		if n := strings.Index(s[i+len(block):], block); n >= 0 {
			return i + n + 2*len(block)
		}
		return len(s)
	}
	end, _ := quotedEnd(s, i)
	return end
}

// quotedEnd returns the index after the quoted text that opens at s[i], or the
// end of s when nothing closes it.
func quotedEnd(s string, i int) (end int, closed bool) {
	quote, _ := openingQuote(s, i)
	level, backslashes := len(quote)-1, 0
	for j := i + len(quote); j < len(s); j++ {
		if s[j] == '\\' {
			backslashes++
			continue
		}
		if quote == "'" && strings.HasPrefix(s[j:], "''") { // SQL has a quote twice
			j++
			backslashes = 0
			continue
		}
		if s[j] == quote[level] && (level == 0 && backslashes%2 == 0 || level > 0 && backslashes <= level) {
			return j + 1, true
		}
		backslashes = 0
	}
	return len(s), false
}

// valueEnd returns the index after the JSON value that starts at s[i].
func valueEnd(s string, i int) int {
	for depth := 0; i < len(s); i++ {
		switch s[i] {
		case '"':
			end := quotedValueEnd(s, i)
			if depth == 0 {
				return end
			}
			i = end - 1
		case '{', '[':
			depth++
		case '}', ']':
			if depth == 0 {
				return i
			}
			if depth--; depth == 0 {
				return i + 1
			}
		case ',', ' ', '\t', '\r', '\n':
			if depth == 0 {
				return i
			}
		}
	}
	return len(s)
}
