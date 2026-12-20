package compute

import (
	"fmt"
	"math/big"
	"regexp"
	"slices"
	"strings"
	"sync"

	"github.com/JSYoo5B/sandstack/internal/platform/integers"
	"github.com/JSYoo5B/sandstack/internal/platform/pythontext"
)

const flavorExtraSpecValidationVersion = 86

type extraSpecValueKind int

const (
	extraSpecString extraSpecValueKind = iota
	extraSpecInteger
	extraSpecBoolean
)

type extraSpecParameter struct {
	name, pattern string
}

type extraSpecRule struct {
	name       string
	parameters []extraSpecParameter
	kind       extraSpecValueKind
	pattern    string
	enum       []string
	min, max   *int64
}

type extraSpecValidator struct {
	extraSpecRule
	nameRegex string
	nameMatch *regexp.Regexp
	valueRule *regexp.Regexp
}

type extraSpecRegistry struct {
	validators []*extraSpecValidator
	byName     map[string]*extraSpecValidator
	namespaces []*regexp.Regexp
}

var (
	pythonBooleanStrings = []string{"1", "t", "true", "on", "y", "yes", "0", "f", "false", "off", "n", "no"}
	pythonSpaceClass     = `\t-\r\x1c-\x20\x85\xa0\x{1680}\x{2000}-\x{200a}\x{2028}\x{2029}\x{202f}\x{205f}\x{3000}`
	extraSpecRegistryOf  = sync.OnceValue(newExtraSpecRegistry)
)

func newExtraSpecRegistry() *extraSpecRegistry {
	registry := &extraSpecRegistry{byName: map[string]*extraSpecValidator{}}
	namespaces := map[string]bool{}
	for _, rule := range novaExtraSpecRules() {
		nameRegex := rule.name
		for _, parameter := range rule.parameters {
			nameRegex = strings.ReplaceAll(nameRegex, "{"+parameter.name+"}",
				"(?P<"+parameter.name+">"+parameter.pattern+")")
		}
		validator := &extraSpecValidator{
			extraSpecRule: rule,
			nameRegex:     nameRegex,
			nameMatch:     fullMatchPattern(nameRegex),
		}
		if rule.kind == extraSpecString && rule.pattern != "" {
			validator.valueRule = fullMatchPattern(rule.pattern)
		}
		if _, exists := registry.byName[rule.name]; exists {
			continue
		}
		registry.validators = append(registry.validators, validator)
		registry.byName[rule.name] = validator
		if namespace, _, found := strings.Cut(nameRegex, ":"); found && !namespaces[namespace] {
			namespaces[namespace] = true
			registry.namespaces = append(registry.namespaces, fullMatchPattern(namespace))
		}
	}
	return registry
}

func fullMatchPattern(pattern string) *regexp.Regexp {
	return regexp.MustCompile(`^(?:` + goPatternFromPython(pattern) + `)$`)
}

func goPatternFromPython(pattern string) string {
	var digits strings.Builder
	for _, interval := range integers.DecimalRanges() {
		fmt.Fprintf(&digits, `\x{%x}-\x{%x}`, interval[0], interval[1])
	}
	return strings.NewReplacer(`\d`, "["+digits.String()+"]", `\s`, "["+pythonSpaceClass+"]").Replace(pattern)
}

func validateFlavorExtraSpec(name, value string) (string, bool) {
	registry := extraSpecRegistryOf()
	if validator, ok := registry.byName[name]; ok {
		return validator.validate(value)
	}
	for _, validator := range registry.validators {
		if validator.nameMatch.MatchString(name) {
			return validator.validate(value)
		}
	}
	namespace, _, found := strings.Cut(name, ":")
	if !found {
		return "", true
	}
	for _, pattern := range registry.namespaces {
		if pattern.MatchString(namespace) {
			return fmt.Sprintf("Validation failed; extra spec '%s' does not appear to be a valid extra spec.", name),
				false
		}
	}
	return "", true
}

func (v *extraSpecValidator) validate(value string) (string, bool) {
	switch v.kind {
	case extraSpecInteger:
		return v.validateInteger(value)
	case extraSpecBoolean:
		if !slices.Contains(pythonBooleanStrings, pythontext.Lower(pythontext.TrimSpace(value))) {
			return fmt.Sprintf("Validation failed; '%s' is not a valid boolean-like value.", value), false
		}
	default:
		if v.valueRule != nil {
			if !v.valueRule.MatchString(value) {
				return fmt.Sprintf("Validation failed; '%s' is not of the format '%s'.", value, v.pattern), false
			}
		} else if v.enum != nil && !slices.Contains(v.enum, value) {
			return fmt.Sprintf("Validation failed; '%s' is not one of: %s.", value, strings.Join(v.enum, ", ")), false
		}
	}
	return "", true
}

func (v *extraSpecValidator) validateInteger(value string) (string, bool) {
	canonical, ok := integers.Parse(pythontext.TrimSpace(value))
	if !ok {
		return fmt.Sprintf("Validation failed; '%s' is not a valid integer value.", value), false
	}
	number, _ := new(big.Int).SetString(canonical, 10)
	if v.max != nil && number.Cmp(big.NewInt(*v.max)) > 0 {
		return fmt.Sprintf("Validation failed; '%s' is greater than the max value of '%d'.", canonical, *v.max), false
	}
	if v.min != nil && number.Cmp(big.NewInt(*v.min)) < 0 {
		return fmt.Sprintf("Validation failed; '%s' is less than the min value of '%d'.", canonical, *v.min), false
	}
	return "", true
}
