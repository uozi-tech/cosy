package rulecheck

import (
	"fmt"
	"math"
	"net"
	"net/mail"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-playground/validator/v10"
	"github.com/shopspring/decimal"
	"github.com/uozi-tech/cosy/internal/structcodec"
)

var (
	// safetyUnicodeRegex is the second alternative of the safety_text rule;
	// the first, `^[a-zA-Z0-9-_./: ]*$`, is evaluated by isSafetyASCII.
	safetyUnicodeRegex = regexp.MustCompile(`^[\p{L}\p{N}-_.—— ]*$`)
	// hostnameRegex is validator's hostnameRegexStringRFC1123: labels must end
	// with an alphanumeric character.
	hostnameRegex = regexp.MustCompile(`^[a-zA-Z0-9]([a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?(\.[a-zA-Z0-9]([a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?)*$`)
	// emailRegex is validator's emailRegexString, so the compiled "email" rule
	// accepts exactly what the validator fallback accepts.
	emailRegex = regexp.MustCompile("^(?:(?:(?:(?:[a-zA-Z]|\\d|[!#\\$%&'\\*\\+\\-\\/=\\?\\^_`{\\|}~]|[\\x{00A0}-\\x{D7FF}\\x{F900}-\\x{FDCF}\\x{FDF0}-\\x{FFEF}])+(?:\\.([a-zA-Z]|\\d|[!#\\$%&'\\*\\+\\-\\/=\\?\\^_`{\\|}~]|[\\x{00A0}-\\x{D7FF}\\x{F900}-\\x{FDCF}\\x{FDF0}-\\x{FFEF}])+)*)|(?:(?:\\x22)(?:(?:(?:(?:\\x20|\\x09)*(?:\\x0d\\x0a))?(?:\\x20|\\x09)+)?(?:(?:[\\x01-\\x08\\x0b\\x0c\\x0e-\\x1f\\x7f]|\\x21|[\\x23-\\x5b]|[\\x5d-\\x7e]|[\\x{00A0}-\\x{D7FF}\\x{F900}-\\x{FDCF}\\x{FDF0}-\\x{FFEF}])|(?:(?:[\\x01-\\x09\\x0b\\x0c\\x0d-\\x7f]|[\\x{00A0}-\\x{D7FF}\\x{F900}-\\x{FDCF}\\x{FDF0}-\\x{FFEF}]))))*(?:(?:(?:\\x20|\\x09)*(?:\\x0d\\x0a))?(\\x20|\\x09)+)?(?:\\x22))))@(?:(?:(?:[a-zA-Z]|\\d|[\\x{00A0}-\\x{D7FF}\\x{F900}-\\x{FDCF}\\x{FDF0}-\\x{FFEF}])|(?:(?:[a-zA-Z]|\\d|[\\x{00A0}-\\x{D7FF}\\x{F900}-\\x{FDCF}\\x{FDF0}-\\x{FFEF}])(?:[a-zA-Z]|\\d|-|\\.|~|[\\x{00A0}-\\x{D7FF}\\x{F900}-\\x{FDCF}\\x{FDF0}-\\x{FFEF}])*(?:[a-zA-Z]|\\d|[\\x{00A0}-\\x{D7FF}\\x{F900}-\\x{FDCF}\\x{FDF0}-\\x{FFEF}])))\\.)+(?:(?:[a-zA-Z]|[\\x{00A0}-\\x{D7FF}\\x{F900}-\\x{FDCF}\\x{FDF0}-\\x{FFEF}])|(?:(?:[a-zA-Z]|[\\x{00A0}-\\x{D7FF}\\x{F900}-\\x{FDCF}\\x{FDF0}-\\x{FFEF}])(?:[a-zA-Z]|\\d|-|\\.|~|[\\x{00A0}-\\x{D7FF}\\x{F900}-\\x{FDCF}\\x{FDF0}-\\x{FFEF}])*(?:[a-zA-Z]|[\\x{00A0}-\\x{D7FF}\\x{F900}-\\x{FDCF}\\x{FDF0}-\\x{FFEF}])))\\.?$")
)

func compileBuiltin(name, param string, hasParam bool, token string, nullable bool) (check, error) {
	switch name {
	case "required":
		if hasParam {
			return check{}, fmt.Errorf("required does not accept parameters")
		}
		// "0" is not empty, though it becomes the number 0
		if nullable {
			return check{sent: requiredNullableCheck, literal: true}, nil
		}
		return check{sent: requiredCheck, literal: true}, nil
	case "omitempty":
		if hasParam {
			return check{}, fmt.Errorf("omitempty does not accept parameters")
		}
		if nullable {
			return check{sent: omitEmptyNullableCheck, literal: true, omits: true}, nil
		}
		return check{sent: omitEmptyCheck, stored: omitEmptyCheck, omits: true}, nil
	case "omitzero":
		// validator's omitzero tests the zero value even for interface-wrapped
		// elements, so it never takes the nullable variant.
		if hasParam {
			return check{}, fmt.Errorf("omitzero does not accept parameters")
		}
		return check{sent: omitEmptyCheck, stored: omitEmptyCheck, omits: true}, nil
	case "notrim":
		// Only tells the payload pipeline not to trim the field.
		if hasParam {
			return check{}, fmt.Errorf("notrim does not accept parameters")
		}
		return check{}, nil
	case "omitnil":
		if hasParam {
			return check{}, fmt.Errorf("omitnil does not accept parameters")
		}
		return check{sent: omitNilCheck, literal: true}, nil
	case "email":
		return stringCheck(validEmail, hasParam, name)
	case "url":
		return stringCheck(validURL, hasParam, name)
	case "date":
		return stringCheck(IsDate, hasParam, name)
	case "safety_text":
		return stringCheck(IsSafetyText, hasParam, name)
	case "hostname_port":
		return stringCheck(validHostnamePort, hasParam, name)
	case "max", "min":
		if !hasParam || param == "" {
			return check{}, fmt.Errorf("%s requires a parameter", name)
		}
		limit, err := parseLimit(param)
		if err != nil {
			return check{}, fmt.Errorf("invalid %s parameter %q", name, param)
		}
		compare := compareCheck(limit, comparisons[name])
		return check{sent: compare, stored: compare}, nil
	case "gte", "gt", "lte", "lt", "len":
		// validator compares a sent value of unknown type, and times. It also
		// rejects everything if the parameter is missing or not a number.
		limit, err := parseLimit(param)
		if err != nil {
			return check{sent: fallbackCheck(token)}, nil
		}
		return check{sent: fallbackCheck(token), stored: compareCheck(limit, comparisons[name])}, nil
	case "eq", "ne":
		if !hasParam {
			return check{sent: fallbackCheck(token)}, nil
		}
		expected := parseLiteral(param)
		return check{sent: fallbackCheck(token), stored: func(_ *validator.Validate, value any) checkResult {
			result := expected.equals(value)
			if result == checkUnsupported && expected.isNumber {
				result = compareLimit(value, expected.number, comparison{equal: true}) // the size of a collection
			}
			switch {
			case name == "ne" && result == checkPass:
				return checkFail
			case name == "ne" && result == checkFail:
				return checkPass
			}
			return result
		}}, nil
	case "oneof":
		if !hasParam || strings.TrimSpace(param) == "" {
			return check{}, fmt.Errorf("oneof requires at least one value")
		}
		values, err := parseOneOf(param)
		if err != nil {
			return check{}, err
		}
		oneOf := func(_ *validator.Validate, value any) checkResult {
			result := checkUnsupported
			for _, expected := range values {
				if result = expected.equals(value); result != checkFail {
					break
				}
			}
			return result
		}
		return check{sent: oneOf, stored: oneOf}, nil
	default:
		return check{sent: fallbackCheck(token)}, nil
	}
}

func stringCheck(validate func(string) bool, hasParam bool, name string) (check, error) {
	if hasParam {
		return check{}, fmt.Errorf("%s does not accept parameters", name)
	}
	return check{sent: func(_ *validator.Validate, value any) checkResult {
		text, ok := value.(string)
		if !ok {
			return checkUnsupported
		}
		if validate(text) {
			return checkPass
		}
		return checkFail
	}}, nil
}

func requiredCheck(_ *validator.Validate, value any) checkResult {
	switch value := value.(type) {
	case nil:
		return checkFail
	case string:
		if value == "" {
			return checkFail
		}
	case bool:
		if !value {
			return checkFail
		}
	case int:
		if value == 0 {
			return checkFail
		}
	case int8:
		if value == 0 {
			return checkFail
		}
	case int16:
		if value == 0 {
			return checkFail
		}
	case int32:
		if value == 0 {
			return checkFail
		}
	case int64:
		if value == 0 {
			return checkFail
		}
	case uint:
		if value == 0 {
			return checkFail
		}
	case uint8:
		if value == 0 {
			return checkFail
		}
	case uint16:
		if value == 0 {
			return checkFail
		}
	case uint32:
		if value == 0 {
			return checkFail
		}
	case uint64:
		if value == 0 {
			return checkFail
		}
	case uintptr:
		if value == 0 {
			return checkFail
		}
	case float32:
		if value == 0 {
			return checkFail
		}
	case float64:
		if value == 0 {
			return checkFail
		}
	case []any:
		// validator's required checks nil-ness, not collection length.
		if value == nil {
			return checkFail
		}
	case []string:
		if value == nil {
			return checkFail
		}
	case map[string]any:
		if value == nil {
			return checkFail
		}
	case decimal.Decimal:
		if value.IsZero() {
			return checkFail
		}
	default:
		return checkUnsupported
	}
	return checkPass
}

// isNilValue reports whether value is nil or a typed nil collection, the only
// states validator treats as "empty" for interface-wrapped values.
func isNilValue(value any) bool {
	switch value := value.(type) {
	case nil:
		return true
	case []any:
		return value == nil
	case []string:
		return value == nil
	case map[string]any:
		return value == nil
	}
	return false
}

func requiredNullableCheck(_ *validator.Validate, value any) checkResult {
	if isNilValue(value) {
		return checkFail
	}
	return checkPass
}

func omitEmptyNullableCheck(_ *validator.Validate, value any) checkResult {
	if isNilValue(value) {
		return checkSkip
	}
	return checkPass
}

// omitNilCheck skips typed nil collections only: validator does not treat an
// untyped nil map value as nil here (the following checks still run and fail
// through the fallback), and typed nil pointers reach the fallback unchanged.
func omitNilCheck(_ *validator.Validate, value any) checkResult {
	switch value := value.(type) {
	case []any:
		if value == nil {
			return checkSkip
		}
	case []string:
		if value == nil {
			return checkSkip
		}
	case map[string]any:
		if value == nil {
			return checkSkip
		}
	}
	return checkPass
}

func omitEmptyCheck(validate *validator.Validate, value any) checkResult {
	switch requiredCheck(validate, value) {
	case checkFail:
		return checkSkip
	case checkUnsupported:
		return checkUnsupported
	default:
		return checkPass
	}
}

func defaultCheck(validate *validator.Validate, value any) checkResult {
	if requiredCheck(validate, value) == checkFail {
		return checkPass
	}
	return checkFail
}

// limitParam holds the parameter of a comparison parsed once per rule, in the
// form each kind of number is compared in.
type limitParam struct {
	signed     int64
	signedOK   bool
	unsigned   uint64
	unsignedOK bool
	float      float64
	decimal    decimal.Decimal
}

// parseLimit parses the parameter of a comparison. Integer literals use base 0
// as validator does (so 0x10 and 010 are accepted); the float form is derived
// from the integer parse when the literal is not a valid float.
func parseLimit(param string) (limitParam, error) {
	var limit limitParam
	var err error
	limit.signed, err = strconv.ParseInt(param, 0, 64)
	limit.signedOK = err == nil
	limit.unsigned, err = strconv.ParseUint(param, 0, 64)
	limit.unsignedOK = err == nil
	float, err := strconv.ParseFloat(param, 64)
	switch {
	case err == nil && !math.IsNaN(float) && !math.IsInf(float, 0):
		limit.float = float
	case limit.signedOK:
		limit.float = float64(limit.signed)
	case limit.unsignedOK:
		limit.float = float64(limit.unsigned)
	default:
		return limitParam{}, fmt.Errorf("not a finite number")
	}
	if limit.decimal, err = decimal.NewFromString(param); err != nil {
		limit.decimal = decimal.NewFromFloat(limit.float)
	}
	return limit, nil
}

// comparison tells on which sides of the limit a value is accepted.
type comparison struct{ below, equal, above bool }

var comparisons = map[string]comparison{
	"min": {equal: true, above: true},
	"gte": {equal: true, above: true},
	"gt":  {above: true},
	"max": {below: true, equal: true},
	"lte": {below: true, equal: true},
	"lt":  {below: true},
	"len": {equal: true},
}

func compareCheck(limit limitParam, accepted comparison) checkFn {
	return func(_ *validator.Validate, value any) checkResult { return compareLimit(value, limit, accepted) }
}

// compareLimit compares a number, or the size of a string or collection.
func compareLimit(value any, limit limitParam, accepted comparison) checkResult {
	switch value := value.(type) {
	case string:
		return compareSize(utf8.RuneCountInString(value), limit, accepted)
	case []any:
		return compareSize(len(value), limit, accepted)
	case []string:
		return compareSize(len(value), limit, accepted)
	case map[string]any:
		return compareSize(len(value), limit, accepted)
	case structcodec.Length:
		return compareSize(int(value), limit, accepted)
	case int:
		return compareSigned(int64(value), limit, accepted)
	case int8:
		return compareSigned(int64(value), limit, accepted)
	case int16:
		return compareSigned(int64(value), limit, accepted)
	case int32:
		return compareSigned(int64(value), limit, accepted)
	case int64:
		return compareSigned(value, limit, accepted)
	case uint:
		return compareUnsigned(uint64(value), limit, accepted)
	case uint8:
		return compareUnsigned(uint64(value), limit, accepted)
	case uint16:
		return compareUnsigned(uint64(value), limit, accepted)
	case uint32:
		return compareUnsigned(uint64(value), limit, accepted)
	case uint64:
		return compareUnsigned(value, limit, accepted)
	case uintptr:
		return compareUnsigned(uint64(value), limit, accepted)
	case float32:
		return compareOrdered(float64(value), limit.float, accepted)
	case float64:
		return compareOrdered(value, limit.float, accepted)
	case decimal.Decimal:
		return compareOrdered(int64(value.Cmp(limit.decimal)), 0, accepted)
	default:
		return checkUnsupported
	}
}

func compareSize(size int, limit limitParam, accepted comparison) checkResult {
	if !limit.signedOK {
		return checkFail
	}
	return compareOrdered(int64(size), limit.signed, accepted)
}

func compareSigned(actual int64, limit limitParam, accepted comparison) checkResult {
	if !limit.signedOK {
		return compareOrdered(float64(actual), limit.float, accepted)
	}
	return compareOrdered(actual, limit.signed, accepted)
}

func compareUnsigned(actual uint64, limit limitParam, accepted comparison) checkResult {
	if !limit.unsignedOK {
		return compareOrdered(float64(actual), limit.float, accepted)
	}
	return compareOrdered(actual, limit.unsigned, accepted)
}

func compareOrdered[T int64 | uint64 | float64](actual, limit T, accepted comparison) checkResult {
	if accepted.below && actual < limit || accepted.equal && actual == limit || accepted.above && actual > limit {
		return checkPass
	}
	return checkFail
}

// literal is a value given in a rule, to be compared with values of any type.
type literal struct {
	text     string
	number   limitParam
	isNumber bool
}

func parseLiteral(text string) literal {
	number, err := parseLimit(text)
	return literal{text: text, number: number, isNumber: err == nil}
}

func (expected literal) equals(value any) checkResult {
	switch value := value.(type) {
	case string:
		if value == expected.text {
			return checkPass
		}
		return checkFail
	case bool:
		flag, err := strconv.ParseBool(expected.text)
		switch {
		case err != nil:
			return checkUnsupported
		case flag == value:
			return checkPass
		}
		return checkFail
	case nil, []any, []string, map[string]any, structcodec.Length:
		return checkUnsupported
	}
	if !expected.isNumber {
		return checkFail
	}
	return compareLimit(value, expected.number, comparison{equal: true})
}

// validEmail mirrors validator's isEmail: net/mail must parse the address and
// validator's email regex must match it.
func validEmail(value string) bool {
	if _, err := mail.ParseAddress(value); err != nil {
		return false
	}
	return emailRegex.MatchString(value)
}

func validURL(value string) bool {
	if value == "" {
		return false
	}
	parsed, err := url.Parse(strings.ToLower(value))
	if err != nil || parsed.Scheme == "" {
		return false
	}
	if parsed.Scheme == "file" {
		return parsed.Path != "" && parsed.Path != "/"
	}
	return parsed.Host != "" || parsed.Fragment != "" || parsed.Opaque != ""
}

// IsDate reports whether value is a valid YYYY-MM-DD date. It backs both the
// compiled "date" rule and valid.IsDate.
func IsDate(value string) bool {
	if len(value) != len("2006-01-02") {
		return false
	}
	_, err := time.Parse("2006-01-02", value)
	return err == nil
}

// IsSafetyText reports whether value only contains characters allowed by the
// "safety_text" rule. It backs both the compiled rule and valid.SafetyText.
func IsSafetyText(value string) bool {
	return isSafetyASCII(value) || safetyUnicodeRegex.MatchString(value)
}

// isSafetyASCII is `^[a-zA-Z0-9-_./: ]*$` as a byte loop: the common case
// (ASCII identifiers, paths, timestamps) never reaches the regexp engine.
func isSafetyASCII(value string) bool {
	for i := 0; i < len(value); i++ {
		switch c := value[i]; {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		case c == '-', c == '_', c == '.', c == '/', c == ':', c == ' ':
		default:
			return false
		}
	}
	return true
}

func validHostnamePort(value string) bool {
	host, port, err := net.SplitHostPort(value)
	if err != nil {
		return false
	}
	portNumber, err := strconv.ParseInt(port, 10, 32)
	if err != nil || portNumber < 1 || portNumber > 65535 {
		return false
	}
	return host == "" || hostnameRegex.MatchString(host)
}

func parseOneOf(param string) ([]literal, error) {
	values := make([]literal, 0, 4)
	for len(param) > 0 {
		param = strings.TrimLeft(param, " ")
		if param == "" {
			break
		}
		if param[0] != '\'' {
			end := strings.IndexByte(param, ' ')
			if end < 0 {
				end = len(param)
			}
			values = append(values, parseLiteral(param[:end]))
			param = param[end:]
			continue
		}
		param = param[1:]
		end := strings.IndexByte(param, '\'')
		if end < 0 {
			return nil, fmt.Errorf("unclosed oneof parameter")
		}
		values = append(values, parseLiteral(param[:end]))
		param = param[end+1:]
		if param != "" && param[0] != ' ' {
			return nil, fmt.Errorf("malformed oneof parameter")
		}
	}
	if len(values) == 0 {
		return nil, fmt.Errorf("oneof requires at least one value")
	}
	return values, nil
}
