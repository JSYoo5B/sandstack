package policy

import (
	"strings"

	"github.com/JSYoo5B/sandstack/internal/platform/pythontext"
)

type Check interface {
	String() string
	check(target Target, creds map[string]any, rules ruleSet) bool
}

type ruleSet interface {
	lookup(name string) (Check, bool)
}

type trueCheck struct{}

func (trueCheck) String() string { return "@" }

func (trueCheck) check(Target, map[string]any, ruleSet) bool { return true }

type falseCheck struct{}

func (falseCheck) String() string { return "!" }

func (falseCheck) check(Target, map[string]any, ruleSet) bool { return false }

type notCheck struct {
	rule Check
}

func (c *notCheck) String() string { return "not " + c.rule.String() }

func (c *notCheck) check(target Target, creds map[string]any, rules ruleSet) bool {
	return !c.rule.check(target, creds, rules)
}

type andCheck struct {
	rules []Check
}

func (c *andCheck) String() string { return joinChecks(c.rules, " and ") }

func (c *andCheck) check(target Target, creds map[string]any, rules ruleSet) bool {
	for _, rule := range c.rules {
		if !rule.check(target, creds, rules) {
			return false
		}
	}
	return true
}

type orCheck struct {
	rules []Check
}

func (c *orCheck) String() string { return joinChecks(c.rules, " or ") }

func (c *orCheck) check(target Target, creds map[string]any, rules ruleSet) bool {
	for _, rule := range c.rules {
		if rule.check(target, creds, rules) {
			return true
		}
	}
	return false
}

func joinChecks(checks []Check, separator string) string {
	parts := make([]string, len(checks))
	for i, check := range checks {
		parts[i] = check.String()
	}
	return "(" + strings.Join(parts, separator) + ")"
}

type ruleCheck struct {
	match string
}

func (c *ruleCheck) String() string { return "rule:" + c.match }

func (c *ruleCheck) check(target Target, creds map[string]any, rules ruleSet) bool {
	rule, ok := rules.lookup(c.match)
	if !ok {
		return false
	}
	return rule.check(target, creds, rules)
}

type roleCheck struct {
	match string
}

func (c *roleCheck) String() string { return "role:" + c.match }

func (c *roleCheck) check(target Target, creds map[string]any, _ ruleSet) bool {
	match, ok := interpolate(c.match, target)
	if !ok {
		return false
	}
	roles, ok := creds["roles"]
	if !ok {
		return false
	}
	match = pythontext.Lower(match)
	for _, role := range sequence(roles) {
		if name, ok := role.(string); ok && pythontext.Lower(name) == match {
			return true
		}
	}
	return false
}

type genericCheck struct {
	kind    string
	match   string
	literal *string
}

func newGenericCheck(kind, match string) *genericCheck {
	c := &genericCheck{kind: kind, match: match}
	if value, ok := literalString(kind); ok {
		c.literal = &value
	}
	return c
}

func (c *genericCheck) String() string { return c.kind + ":" + c.match }

func (c *genericCheck) check(target Target, creds map[string]any, _ ruleSet) bool {
	match, ok := interpolate(c.match, target)
	if !ok {
		return false
	}
	if c.literal != nil {
		return match == *c.literal
	}
	return findInDict(creds, strings.Split(c.kind, "."), match)
}

func findInDict(value any, path []string, match string) bool {
	if len(path) == 0 {
		return match == pythonStr(value)
	}
	mapping, ok := asMapping(value)
	if !ok {
		return false
	}
	next, ok := mapping[path[0]]
	if !ok {
		return false
	}
	if items, ok := asList(next); ok {
		for _, item := range items {
			if findInDict(item, path[1:], match) {
				return true
			}
		}
		return false
	}
	return findInDict(next, path[1:], match)
}

func interpolate(format string, target Target) (string, bool) {
	var out strings.Builder
	for i := 0; i < len(format); i++ {
		if format[i] != '%' {
			out.WriteByte(format[i])
			continue
		}
		i++
		if i >= len(format) {
			return "", false
		}
		if format[i] == '%' {
			out.WriteByte('%')
			continue
		}
		if format[i] != '(' {
			return "", false
		}
		end := strings.IndexByte(format[i:], ')')
		if end < 0 {
			return "", false
		}
		key := format[i+1 : i+end]
		i += end + 1
		if i >= len(format) || format[i] != 's' {
			return "", false
		}
		value, ok := target[key]
		if !ok {
			return "", false
		}
		out.WriteString(pythonStr(value))
	}
	return out.String(), true
}
