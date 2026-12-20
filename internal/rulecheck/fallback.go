package rulecheck

import (
	"encoding/json"

	"github.com/go-playground/validator/v10"
	"github.com/shopspring/decimal"
	"github.com/uozi-tech/cosy/internal/structcodec"
)

func fallbackCheck(rule string) checkFn {
	return func(validate *validator.Validate, value any) checkResult {
		return runFallback(validate, value, rule)
	}
}

// storedFallbackCheck hands the stored value to validator in a type it knows.
func storedFallbackCheck(rule string) checkFn {
	return func(validate *validator.Validate, value any) checkResult {
		switch stored := value.(type) {
		case decimal.Decimal:
			value = stored.InexactFloat64()
		case structcodec.Length:
			value = make([]struct{}, stored)
		}
		return runFallback(validate, value, rule)
	}
}

// sentValue is value but for an integer too big for a uint64: rules expect a
// number, not a string.
func sentValue(value any) any {
	if number, ok := value.(json.Number); ok {
		float, _ := number.Float64()
		return float
	}
	return value
}

func runFallback(validate *validator.Validate, value any, rule string) (result checkResult) {
	if validate == nil {
		return checkFail
	}
	defer func() {
		if recover() != nil {
			result = checkFail
		}
	}()
	if validate.Var(sentValue(value), rule) != nil {
		return checkFail
	}
	return checkPass
}
