package cosy

import (
	jsonv1 "encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/uozi-tech/cosy/settings"
)

// decodeOptions defines the contract shared by every request-body decode:
//
//   - DefaultOptionsV1 keeps encoding/json v1 semantics for struct targets
//     (case-insensitive member matching, null leaves pre-populated fields,
//     `,string` and other legacy tag shapes keep working), so BindAndValid
//     behaves as it did under gin's ShouldBindJSON;
//   - on top of that, duplicate object keys are rejected instead of
//     last-wins (closes the parser-differential ambiguity of corpus E) and
//     invalid UTF-8 is rejected instead of being coerced to U+FFFD (corpus D).
//
// Raw control characters are rejected, strings are always copied (I3) and
// nesting is capped at the decoder's max depth. Do not re-add
// jsontext.AllowDuplicateNames / AllowInvalidUTF8 for convenience; both
// loosen a security property.
var decodeOptions = jsonv2.JoinOptions(
	jsonv1.DefaultOptionsV1(),
	jsontext.AllowDuplicateNames(false),
	jsontext.AllowInvalidUTF8(false),
)

// decodeJSON decodes a request body with encoding/json/v2 and decodeOptions.
func decodeJSON(raw []byte, dst any) error {
	return jsonv2.Unmarshal(raw, dst, decodeOptions)
}

// exactIntegers is decodeOptions for a payload map that holds large integers.
var exactIntegers = jsonv2.JoinOptions(decodeOptions, jsonv2.WithUnmarshalers(
	jsonv2.UnmarshalFromFunc(func(decoder *jsontext.Decoder, value *any) error {
		if decoder.PeekKind() != jsontext.KindNumber {
			return errors.ErrUnsupported
		}
		literal, err := decoder.ReadValue()
		if err != nil {
			return err
		}
		*value, err = payloadNumber(string(literal))
		return err
	}),
))

// decodePayload is decodeJSON for a payload map. Its numbers are float64, which
// hooks rely on, but for the integers beyond 1<<53, where float64 starts to
// skip some: those are int64, uint64 if too big for it, or else json.Number.
func decodePayload(raw []byte, dst *map[string]any) error {
	if !mayHoldLargeInteger(raw) {
		return decodeJSON(raw, dst)
	}
	if jsonv2.Unmarshal(raw, dst, exactIntegers) == nil {
		return nil
	}
	// It fails for the same bodies, but the plain decoder says where
	clear(*dst)
	return decodeJSON(raw, dst)
}

// mayHoldLargeInteger reports whether raw has 16 digits in a row, as many as
// 1<<53 has. Such a run covers one of every 16 bytes, so only those are read.
func mayHoldLargeInteger(raw []byte) bool {
	const digits = 16
	isDigit := func(i int) bool { return i >= 0 && i < len(raw) && raw[i] >= '0' && raw[i] <= '9' }
	for i := digits - 1; i < len(raw); i += digits {
		if !isDigit(i) {
			continue
		}
		start, end := i, i+1
		for isDigit(start-1) && end-start < digits {
			start--
		}
		for isDigit(end) && end-start < digits {
			end++
		}
		if end-start == digits {
			return true
		}
	}
	return false
}

func payloadNumber(literal string) (any, error) {
	const limit = 1 << 53
	number, err := strconv.ParseFloat(literal, 64)
	if err != nil {
		return nil, errors.Unwrap(err)
	}
	if number > -limit && number < limit || strings.ContainsAny(literal, ".eE") {
		return number, nil
	}
	if signed, err := strconv.ParseInt(literal, 10, 64); err == nil {
		if signed == limit || signed == -limit {
			return number, nil
		}
		return signed, nil
	}
	if unsigned, err := strconv.ParseUint(literal, 10, 64); err == nil {
		return unsigned, nil
	}
	return jsonv1.Number(literal), nil
}

// isPayloadError reports whether err describes a malformed or ill-typed
// request body (as opposed to an I/O or server-side failure).
func isPayloadError(err error) bool {
	var (
		syntactic *jsontext.SyntacticError
		semantic  *jsonv2.SemanticError
		v1Syntax  *jsonv1.SyntaxError
		v1Type    *jsonv1.UnmarshalTypeError
	)
	return errors.As(err, &syntactic) || errors.As(err, &semantic) ||
		errors.As(err, &v1Syntax) || errors.As(err, &v1Type) ||
		errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.EOF)
}

func payloadMaxBytes() int64 {
	return settings.ServerSettings.PayloadLimit()
}

// bindJSONPayload reads the size-limited request body and decodes it into dst.
func bindJSONPayload(c *gin.Context, dst any) error {
	raw, err := readPayload(c)
	if err != nil {
		return err
	}
	return decodeJSON(raw, dst)
}

func readPayload(c *gin.Context) ([]byte, error) {
	if c.Request == nil || c.Request.Body == nil {
		return nil, errors.New("invalid request")
	}
	body := io.Reader(c.Request.Body)
	limit := payloadMaxBytes()
	if limit >= 0 {
		body = http.MaxBytesReader(c.Writer, c.Request.Body, limit)
	}
	return readBody(body, c.Request.ContentLength, limit)
}

// maxBodyPreallocation bounds the buffer reserved for a body before any of it
// has arrived. Content-Length is only a claim: connections that announce a
// large body and send nothing must stay cheap.
const maxBodyPreallocation = 64 << 10

// readBody is io.ReadAll with the buffer sized up front from Content-Length
// (capped by the body limit), so a typical request is read in one allocation
// instead of doubling from 512 bytes.
func readBody(body io.Reader, contentLength, limit int64) ([]byte, error) {
	size := int64(512)
	if contentLength > 0 {
		size = min(contentLength, maxBodyPreallocation)
	}
	if limit >= 0 {
		size = min(size, limit)
	}
	size++ // so the final Read sees io.EOF without growing
	buf := make([]byte, 0, size)
	for {
		if len(buf) == cap(buf) {
			buf = append(buf, 0)[:len(buf)]
		}
		n, err := body.Read(buf[len(buf):cap(buf)])
		buf = buf[:len(buf)+n]
		if err != nil {
			if err == io.EOF {
				return buf, nil
			}
			return buf, err
		}
	}
}
