package rulecheck

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/go-playground/validator/v10"
)

const maxRuleLength = 64 << 10

type checkResult uint8

const (
	checkPass checkResult = iota
	checkFail
	checkSkip
	checkUnsupported
)

type checkFn func(*validator.Validate, any) checkResult

// check is one token of a rule. The value may be sent as another type than its
// field has: "18" for an int is stored as 18, and 8 for a string as "8". What
// was sent must not decide about what is stored.
type check struct {
	// sent judges the value as it was sent. If the field is a string it gets
	// the string that is stored, unless literal is set.
	sent    checkFn
	literal bool
	// stored, if set, judges the value that is stored instead, when the type
	// of the field is known and the value can be converted to it.
	stored checkFn
	// omits marks omitempty. A lone "" for a list is stored as a list of one,
	// but was sent to mean none.
	omits bool
	// dive judges the elements of a collection instead of sent.
	dive *diveRule
}

type compiledRule struct {
	checks []check
	// typed is set if any of the checks depends on the type of the field.
	typed bool
	err   error
}

var ruleCache sync.Map

func getRule(rule string) compiledRule {
	if cached, ok := ruleCache.Load(rule); ok {
		return cached.(compiledRule)
	}

	compiled := compile(rule)
	actual, _ := ruleCache.LoadOrStore(rule, compiled)
	return actual.(compiledRule)
}

func compile(rule string) compiledRule {
	return compileRule(rule, false)
}

// compileRule compiles a rule string. nullable selects validator's semantics
// for interface-wrapped values (the elements of a []any under dive): required
// fails only on nil and omitempty/omitzero skip only nil, instead of the
// zero-value semantics used for top-level map values.
func compileRule(rule string, nullable bool) compiledRule {
	if len(rule) > maxRuleLength {
		return compiledRule{err: fmt.Errorf("rule exceeds %d bytes", maxRuleLength)}
	}
	if rule == "" || rule == "-" {
		return compiledRule{}
	}

	parts := strings.Split(rule, ",")
	checks := make([]check, 0, len(parts))
	for i := 0; i < len(parts); i++ {
		token := parts[i]
		if token == "" {
			return compiledRule{err: errors.New("empty validation tag")}
		}

		name, param, hasParam := strings.Cut(token, "=")
		if name == "dive" {
			if hasParam {
				return compiledRule{err: errors.New("dive does not accept parameters")}
			}
			if i == len(parts)-1 {
				return compiledRule{err: errors.New("dive requires an element rule")}
			}
			elementRule := strings.Join(parts[i+1:], ",")
			element := compileRule(elementRule, false)
			if element.err != nil {
				return element
			}
			nullableElement := compileRule(elementRule, true)
			if nullableElement.err != nil {
				return nullableElement
			}
			checks = append(checks, check{dive: &diveRule{
				checks:         element.checks,
				nullableChecks: nullableElement.checks,
				rule:           elementRule,
			}})
			break
		}

		if needsValidator(name, token) {
			compiled := check{sent: fallbackCheck(token)}
			if strings.ContainsRune(token, '|') {
				compiled.stored = storedFallbackCheck(token)
			}
			checks = append(checks, compiled)
			continue
		}
		compiled, err := compileBuiltin(name, param, hasParam, token, nullable)
		if err != nil {
			return compiledRule{err: err}
		}
		if compiled.sent != nil {
			checks = append(checks, compiled)
		}
	}
	// With nothing left to skip it has no effect
	for len(checks) > 0 && checks[len(checks)-1].omits {
		checks = checks[:len(checks)-1]
	}
	typed := slices.ContainsFunc(checks, func(c check) bool { return !c.literal })
	return compiledRule{checks: checks, typed: typed}
}

// needsValidator reports whether a token must be evaluated by validator itself:
// the tag was overridden through Override, or the token uses validator syntax
// the built-in compiler does not model ('|' alternatives, 0x2C / 0x7C escapes).
func needsValidator(name, token string) bool {
	return isOverridden(name) ||
		strings.ContainsRune(token, '|') ||
		strings.Contains(token, "0x2C") ||
		strings.Contains(token, "0x7C")
}
