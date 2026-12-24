package loadbalancer

import (
	"errors"
	"regexp"
	"regexp/syntax"
	"slices"
	"strings"
	"unicode"

	domain "github.com/JSYoo5B/sandstack/internal/domain/loadbalancer"
)

// https://github.com/openstack/octavia/blob/3a4942cab2dcfb33753e8ae148825bcd5d768e3c/octavia/common/constants.py#L272-L286
var (
	headerName        = regexp.MustCompile("^[a-zA-Z0-9!#$%&'*+-.^_`|~]+$")
	cookieValue       = regexp.MustCompile("^[a-zA-Z0-9!#$%&'()*+-./:<=>?@[\\]^_`{|}~]+$")
	headerValue       = regexp.MustCompile("^[a-zA-Z0-9!\"#$%&'()*+,-./:;<=>?@[\\]^_`{|}~\\\\]+$")
	quotedHeaderValue = regexp.MustCompile("^\"[a-zA-Z0-9 \t!\"#$%&'()*+,-./:;<=>?@[\\]^_`{|}~\\\\]*\"$")
	possessive        = regexp.MustCompile(`^([*+?]|\{[^}]*\})\+$`)
	nameField         = regexp.MustCompile(`^([a-zA-Z][A-Za-z0-9-]*)$`)
)

func badRule(message string) error {
	return refuse(KindInvalid, "Error parsing L7Rule: %s", message)
}

func invalidRule(message string) error { return badRule("Invalid L7 Rule: " + message) }

// checkL7Rule checks that the fields of a rule fit together.
// https://github.com/openstack/octavia/blob/3a4942cab2dcfb33753e8ae148825bcd5d768e3c/octavia/common/validate.py
func checkL7Rule(rule domain.L7Rule) error {
	if rule.Value == "" {
		return invalidRule("L7 rule type requires a value")
	}
	switch rule.Type {
	case domain.RuleHeader, domain.RuleCookie:
		if rule.Key == "" {
			return invalidRule("L7 rule type requires a key")
		}
		if !headerName.MatchString(rule.Key) {
			return badRule("Invalid characters in key")
		}
		if rule.Type == domain.RuleCookie {
			return checkComparison(rule, cookieValue.MatchString, "cookie value", domain.L7RuleCompareTypes)
		}
		return checkComparison(rule, isHeaderValue, "header value", domain.L7RuleCompareTypes)
	case domain.RuleHostName, domain.RulePath:
		return checkComparison(rule, isHeaderValue, "comparison value", domain.L7RuleCompareTypes)
	case domain.RuleFileType:
		return checkComparison(rule, isHeaderValue, "comparison value",
			[]string{domain.CompareRegex, domain.CompareEqualTo})
	case domain.RuleSSLConnHasCert, domain.RuleSSLVerifyResult:
		return checkCertificateRule(rule)
	case domain.RuleSSLDNField:
		if rule.CompareType == domain.CompareRegex {
			if err := checkRegex(rule.Value); err != nil {
				return err
			}
		}
		if rule.Key == "" {
			return invalidRule("L7rule type " + rule.Type + " needs to specify a key and a value.")
		}
		if !nameField.MatchString(rule.Key) {
			return invalidRule("Invalid L7rule distinguished name field.")
		}
		return nil
	default:
		return invalidRule("invalid rule type")
	}
}

func isHeaderValue(value string) bool {
	return headerValue.MatchString(value) || quotedHeaderValue.MatchString(value)
}

func checkComparison(rule domain.L7Rule, valid func(string) bool, name string, compareTypes []string) error {
	if !slices.Contains(compareTypes, rule.CompareType) {
		return invalidRule("invalid comparison type for rule type")
	}
	if rule.CompareType == domain.CompareRegex {
		return checkRegex(rule.Value)
	}
	if !valid(rule.Value) {
		return badRule("Invalid characters in " + name)
	}
	return nil
}

func checkCertificateRule(rule domain.L7Rule) error {
	number := !strings.ContainsFunc(rule.Value, func(character rune) bool { return !unicode.IsDigit(character) })
	switch {
	case rule.Key != "":
		return invalidRule("L7rule type " + rule.Type + ` does not use the "key" field.`)
	case rule.Type == domain.RuleSSLConnHasCert && strings.ToLower(rule.Value) != "true":
		return invalidRule("L7rule value " + rule.Value + " is not a boolean True string.")
	case rule.Type == domain.RuleSSLVerifyResult && !number:
		return invalidRule("L7rule type " + rule.Type + " needs a int value, which is >= 0")
	case rule.CompareType != domain.CompareEqualTo:
		return invalidRule("L7rule type " + rule.Type + " only supports the EQUAL_TO compare type.")
	}
	return nil
}

// checkRegex refuses broken patterns. Python also takes constructs that Go
// lacks, such as lookarounds, backreferences, and possessive quantifiers, so those
// are let through.
func checkRegex(pattern string) error {
	_, err := syntax.Parse(pattern, syntax.Perl)
	var problem *syntax.Error
	if !errors.As(err, &problem) {
		return nil
	}
	switch problem.Code {
	case syntax.ErrInvalidPerlOp, syntax.ErrInvalidEscape, syntax.ErrInvalidRepeatSize,
		syntax.ErrLarge, syntax.ErrNestingDepth:
		return nil
	case syntax.ErrInvalidRepeatOp:
		if possessive.MatchString(problem.Expr) {
			return nil
		}
	}
	return badRule("Unable to parse regular expression: " + problem.Error())
}
