package logger

import (
	"strconv"
	"strings"
	"unicode"

	"go.uber.org/zap/buffer"
	"go.uber.org/zap/zapcore"
)

// consoleEncoder keeps an entry on one line. The message often carries input
// from a request, and zap prints it as it is: a line break in it could forge an
// entry, an escape sequence hide one.
type consoleEncoder struct {
	zapcore.Encoder
}

func newConsoleEncoder(config zapcore.EncoderConfig) zapcore.Encoder {
	return consoleEncoder{zapcore.NewConsoleEncoder(config)}
}

func (e consoleEncoder) Clone() zapcore.Encoder {
	return consoleEncoder{e.Encoder.Clone()}
}

func (e consoleEncoder) EncodeEntry(entry zapcore.Entry, fields []zapcore.Field) (*buffer.Buffer, error) {
	entry.Message = escapeControl(entry.Message)
	return e.Encoder.EncodeEntry(entry, fields)
}

// escapeControl writes control characters the way Go source does, \n for a
// line break. Tabs stay, and line breaks at the end are dropped.
func escapeControl(s string) string {
	s = strings.TrimRight(s, "\r\n")
	if !strings.ContainsFunc(s, isConsoleControl) {
		return s
	}
	var out strings.Builder
	for _, r := range s {
		if isConsoleControl(r) {
			quoted := strconv.QuoteRune(r)
			out.WriteString(quoted[1 : len(quoted)-1])
		} else {
			out.WriteRune(r)
		}
	}
	return out.String()
}

func isConsoleControl(r rune) bool {
	return unicode.IsControl(r) && r != '\t' || r == '\u2028' || r == '\u2029'
}
