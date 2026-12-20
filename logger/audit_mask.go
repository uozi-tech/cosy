package logger

import (
	"bytes"
	"encoding/json"
	"mime"
	"net/http"
	"net/url"
	"slices"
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
// compared without regard to case.
type AuditMaskRules struct {
	// Headers are request and response headers that are always masked.
	Headers []string
	// Contains masks every header, query parameter, form field and JSON field
	// whose name contains one of these.
	Contains []string
	// Exclude are full names Contains does not apply to, such as max_tokens.
	Exclude []string
}

// DefaultAuditMaskRules returns a copy of the rules in effect until
// SetAuditMaskRules is called, for a project to extend.
func DefaultAuditMaskRules() AuditMaskRules {
	return AuditMaskRules{
		Headers:  []string{"Authorization", "Proxy-Authorization", "Cookie", "Set-Cookie"},
		Contains: []string{"password", "token", "secret"},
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
	headers, contains, exclude []string
}

func newAuditMask(rules AuditMaskRules) *auditMask {
	lower := func(names []string) []string {
		var out []string
		for _, name := range names {
			if name = strings.ToLower(strings.TrimSpace(name)); name != "" {
				out = append(out, name)
			}
		}
		return out
	}
	return &auditMask{lower(rules.Headers), lower(rules.Contains), lower(rules.Exclude)}
}

func (m *auditMask) hides(name string) bool {
	name = strings.ToLower(name)
	return !slices.Contains(m.exclude, name) &&
		slices.ContainsFunc(m.contains, func(part string) bool { return strings.Contains(name, part) })
}

// header returns h as JSON.
func (m *auditMask) header(h http.Header) string {
	masked := make(http.Header, len(h))
	for name, values := range h {
		hide := slices.Contains(m.headers, strings.ToLower(name)) || m.hides(name)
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

// body does not rely on the content type alone: clients send JSON as a form
// and forms without a type.
func (m *auditMask) body(s, contentType string) string {
	s = m.text(s, 0)
	mediaType, _, _ := mime.ParseMediaType(contentType)
	if start := strings.TrimSpace(s); mediaType == "application/x-www-form-urlencoded" &&
		!strings.HasPrefix(start, "{") && !strings.HasPrefix(start, "[") {
		s = m.form(s, 0)
	}
	return s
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

// text masks the JSON fields and the name=value pairs anywhere in s, which may
// be cut off at the end and need not be valid JSON.
func (m *auditMask) text(s string, depth int) string {
	if depth > maxMaskDepth {
		return s
	}
	return m.params(m.fields(s, depth), depth)
}

// escaped masks inside a percent-encoded value.
func (m *auditMask) escaped(value string, depth int) string {
	decoded := unescape(value)
	if masked := m.text(decoded, depth+1); masked != decoded {
		return url.QueryEscape(masked)
	}
	return value
}

func unescape(s string) string {
	if decoded, err := url.QueryUnescape(s); err == nil {
		return decoded
	}
	return s
}

func (m *auditMask) params(s string, depth int) string {
	const (
		valueEnds = " \t\r\n&\"'<>\\"
		nameEnds  = valueEnds + "?#;,(){}="
	)
	var out strings.Builder
	done, pos, end := 0, 0, 0
	for {
		i := strings.IndexByte(s[pos:], '=')
		if i < 0 {
			break
		}
		name := s[pos : pos+i]
		name = name[strings.LastIndexAny(name, nameEnds)+1:]
		start := pos + i + 1
		pos = start
		sameRun := start < end
		if !sameRun {
			end = len(s)
			if i := strings.IndexAny(s[start:], valueEnds); i >= 0 {
				end = start + i
			}
		}

		value := s[start:end]
		if m.hides(unescape(name)) {
			value = maskedParam
		} else if !sameRun && depth < maxMaskDepth && strings.Contains(value, "%") {
			value = m.escaped(value, depth)
		} else {
			continue
		}
		out.WriteString(s[done:start])
		out.WriteString(value)
		done, pos = end, end
	}
	return out.String() + s[done:]
}

func (m *auditMask) fields(s string, depth int) string {
	var out strings.Builder
	for pos := 0; pos < len(s); {
		i := strings.IndexByte(s[pos:], '"')
		if i < 0 {
			out.WriteString(s[pos:])
			break
		}
		start := pos + i
		out.WriteString(s[pos:start])
		end, closed := stringEnd(s, start, false)
		next := end
		if closed {
			next = skipSpace(s, end)
		}

		switch {
		case !closed && end < len(s): // a line break: the quote opened no string
			out.WriteString(s[start:end])
			pos = end
		case !closed || next == len(s) || strings.IndexByte(",]}", s[next]) >= 0:
			out.WriteString(m.quoted(s[start:end], closed, depth))
			pos = end
		case s[next] == ':':
			value := skipSpace(s, next+1)
			out.WriteString(s[start:value])
			pos = value
			name := s[start+1 : end-1]
			if decoded, ok := unquote(s[start:end]); ok {
				name = decoded
			}
			if value < len(s) && m.hides(name) {
				out.WriteString(`"` + maskedValue + `"`)
				pos = valueEnd(s, value)
			}
		default: // not JSON so far; the closing quote may open a string
			out.WriteString(s[start : end-1])
			pos = end - 1
		}
	}
	return out.String()
}

// quoted masks inside the JSON string s, which lacks its closing quote when
// the text was cut there.
func (m *auditMask) quoted(s string, closed bool, depth int) string {
	if depth >= maxMaskDepth || !strings.Contains(s, `\`) {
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

// stringEnd returns the index after the closing quote of the string that opens
// at s[i], or where it stops without one: at the end of s or, unless lines is
// set, at a line break, which JSON does not allow in a string.
func stringEnd(s string, i int, lines bool) (end int, closed bool) {
	for i++; i < len(s); i++ {
		switch s[i] {
		case '\\':
			i++
		case '"':
			return i + 1, true
		case '\n':
			if !lines {
				return i, false
			}
		}
	}
	return len(s), false
}

// valueEnd returns the index after the JSON value that starts at s[i].
func valueEnd(s string, i int) int {
	for depth := 0; i < len(s); i++ {
		switch s[i] {
		case '"':
			end, _ := stringEnd(s, i, true)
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
