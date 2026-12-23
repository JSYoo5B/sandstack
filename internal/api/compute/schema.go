package compute

import (
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/JSYoo5B/sandstack/internal/platform/pythontext"
)

type schemaError struct {
	path     []string
	instance pyValue
	message  string
	cause    string
}

func (e *schemaError) Error() string {
	if e.cause != "" {
		return e.cause
	}
	if len(e.path) > 0 {
		return fmt.Sprintf("Invalid input for field/attribute %s. Value: %s. %s",
			e.path[len(e.path)-1], e.instance.str(), e.message)
	}
	return e.message
}

type schemaRule func(value pyValue, path []string) *schemaError

type schema []schemaRule

func (s schema) validate(value pyValue) error {
	if err := s.check(value, nil); err != nil {
		return err
	}
	return nil
}

func (s schema) check(value pyValue, path []string) *schemaError {
	for _, rule := range s {
		if err := rule(value, path); err != nil {
			return err
		}
	}
	return nil
}

func invalid(value pyValue, path []string, format string, args ...any) *schemaError {
	return &schemaError{path: path, instance: value, message: fmt.Sprintf(format, args...)}
}

func isType(value pyValue, kind string) bool {
	switch kind {
	case "object":
		return value.kind == pyDict
	case "array":
		return value.kind == pyList
	case "string":
		return value.kind == pyString
	case "integer":
		return value.isInteger()
	case "number":
		return value.isNumber()
	case "boolean":
		return value.kind == pyBool
	default:
		return value.kind == pyNull
	}
}

func typeRule(kinds ...string) schemaRule {
	names := make([]string, len(kinds))
	for i, kind := range kinds {
		names[i] = pythonRepr(kind)
	}
	return func(value pyValue, path []string) *schemaError {
		for _, kind := range kinds {
			if isType(value, kind) {
				return nil
			}
		}
		return invalid(value, path, "%s is not of type %s", value.repr(), strings.Join(names, ", "))
	}
}

func minLengthRule(limit int) schemaRule {
	return func(value pyValue, path []string) *schemaError {
		if value.kind != pyString || utf8.RuneCountInString(value.text) >= limit {
			return nil
		}
		if limit == 1 {
			return invalid(value, path, "%s should be non-empty", value.repr())
		}
		return invalid(value, path, "%s is too short", value.repr())
	}
}

func maxLengthRule(limit int) schemaRule {
	return func(value pyValue, path []string) *schemaError {
		if value.kind != pyString || utf8.RuneCountInString(value.text) <= limit {
			return nil
		}
		return invalid(value, path, "%s is too long", value.repr())
	}
}

type textPattern struct {
	source string
	match  func(string) bool
}

func anchoredPattern(source, goPattern string) textPattern {
	expression := regexp.MustCompile(goPattern)
	return textPattern{source: source, match: func(text string) bool {
		return expression.MatchString(text) || (strings.HasSuffix(text, "\n") &&
			expression.MatchString(strings.TrimSuffix(text, "\n")))
	}}
}

func patternRule(pattern textPattern) schemaRule {
	return func(value pyValue, path []string) *schemaError {
		if value.kind != pyString || pattern.match(value.text) {
			return nil
		}
		return invalid(value, path, "%s does not match %s", value.repr(), pythonRepr(pattern.source))
	}
}

func numberFromString(value pyValue) (pyValue, bool) {
	switch value.kind {
	case pyInt, pyFloat:
		if value.kind == pyFloat && !math.IsInf(value.number, 0) {
			truncated := math.Trunc(value.number)
			return pyValue{kind: pyInt, text: strconv.FormatFloat(truncated, 'f', -1, 64), number: truncated}, true
		}
		return value, true
	case pyBool:
		if value.flag {
			return pyValue{kind: pyInt, text: "1", number: 1}, true
		}
		return pyValue{kind: pyInt, text: "0", number: 0}, true
	case pyString:
		text := strings.TrimFunc(value.text, unicode.IsSpace)
		digits := strings.TrimLeft(text, "+-")
		if digits != "" && strings.Trim(strings.ReplaceAll(digits, "_", ""), "0123456789") == "" &&
			!strings.HasPrefix(digits, "_") && !strings.HasSuffix(digits, "_") && !strings.Contains(digits, "__") &&
			len(text)-len(digits) <= 1 {
			number, _ := strconv.ParseFloat(strings.ReplaceAll(text, "_", ""), 64)
			literal := strings.TrimLeft(strings.ReplaceAll(digits, "_", ""), "0")
			if literal == "" {
				literal = "0"
			} else if strings.HasPrefix(text, "-") {
				literal = "-" + literal
			}
			return pyValue{kind: pyInt, text: literal, number: number}, true
		}
		number, err := strconv.ParseFloat(text, 64)
		if err != nil && !math.IsInf(number, 0) {
			return pyValue{}, false
		}
		return pyValue{kind: pyFloat, text: pythontext.FloatRepr(number), number: number}, true
	}
	return pyValue{}, false
}

func minimumRule(limit float64, literal string) schemaRule {
	return func(value pyValue, path []string) *schemaError {
		number, ok := numberFromString(value)
		if !ok || !(number.number < limit) {
			return nil
		}
		return invalid(value, path, "%s is less than the minimum of %s", number.repr(), literal)
	}
}

func maximumRule(limit float64, literal string) schemaRule {
	return func(value pyValue, path []string) *schemaError {
		number, ok := numberFromString(value)
		if !ok || !(number.number > limit) {
			return nil
		}
		return invalid(value, path, "%s is greater than the maximum of %s", number.repr(), literal)
	}
}

func exclusiveMinimumRule(limit float64, literal string) schemaRule {
	return func(value pyValue, path []string) *schemaError {
		if !value.isNumber() || !(value.number <= limit) {
			return nil
		}
		return invalid(value, path, "%s is less than or equal to the minimum of %s", value.repr(), literal)
	}
}

func enumRule(choices ...pyValue) schemaRule {
	items := make([]string, len(choices))
	for i, choice := range choices {
		items[i] = choice.repr()
	}
	listing := "[" + strings.Join(items, ", ") + "]"
	return func(value pyValue, path []string) *schemaError {
		for _, choice := range choices {
			if choice.kind == value.kind && choice.flag == value.flag && choice.text == value.text {
				return nil
			}
		}
		return invalid(value, path, "%s is not one of %s", value.repr(), listing)
	}
}

type property struct {
	name   string
	schema schema
}

func propertiesRule(properties ...property) schemaRule {
	return func(value pyValue, path []string) *schemaError {
		if value.kind != pyDict {
			return nil
		}
		for _, property := range properties {
			if item, ok := value.field(property.name); ok {
				if err := property.schema.check(item, appendPath(path, property.name)); err != nil {
					return err
				}
			}
		}
		return nil
	}
}

func patternPropertiesRule(pattern textPattern, items schema) schemaRule {
	return func(value pyValue, path []string) *schemaError {
		if value.kind != pyDict {
			return nil
		}
		for _, key := range value.keys {
			if pattern.match(key) {
				if err := items.check(value.fields[key], appendPath(path, key)); err != nil {
					return err
				}
			}
		}
		return nil
	}
}

func requiredRule(names ...string) schemaRule {
	return func(value pyValue, path []string) *schemaError {
		if value.kind != pyDict {
			return nil
		}
		for _, name := range names {
			if _, ok := value.field(name); !ok {
				return invalid(value, path, "%s is a required property", pythonRepr(name))
			}
		}
		return nil
	}
}

func closedRule(names ...string) schemaRule {
	return func(value pyValue, path []string) *schemaError {
		if value.kind != pyDict {
			return nil
		}
		var extras []string
		for _, key := range value.keys {
			if !slices.Contains(names, key) {
				extras = append(extras, key)
			}
		}
		if len(extras) == 0 {
			return nil
		}
		slices.Sort(extras)
		verb := "was"
		if len(extras) > 1 {
			verb = "were"
		}
		return invalid(value, path, "Additional properties are not allowed (%s %s unexpected)", reprList(extras), verb)
	}
}

func closedPatternRule(pattern textPattern) schemaRule {
	return func(value pyValue, path []string) *schemaError {
		if value.kind != pyDict {
			return nil
		}
		var extras []string
		for _, key := range value.keys {
			if !pattern.match(key) {
				extras = append(extras, key)
			}
		}
		if len(extras) == 0 {
			return nil
		}
		slices.Sort(extras)
		verb := "does"
		if len(extras) > 1 {
			verb = "do"
		}
		return invalid(value, path, "%s %s not match any of the regexes: %s",
			reprList(extras), verb, pythonRepr(pattern.source))
	}
}

func minPropertiesRule(limit int) schemaRule {
	return func(value pyValue, path []string) *schemaError {
		if value.kind != pyDict || len(value.keys) >= limit {
			return nil
		}
		if limit == 1 {
			return invalid(value, path, "%s should be non-empty", value.repr())
		}
		return invalid(value, path, "%s does not have enough properties", value.repr())
	}
}

func maxPropertiesRule(limit int) schemaRule {
	return func(value pyValue, path []string) *schemaError {
		if value.kind != pyDict || len(value.keys) <= limit {
			return nil
		}
		return invalid(value, path, "%s has too many properties", value.repr())
	}
}

func itemsRule(items schema) schemaRule {
	return func(value pyValue, path []string) *schemaError {
		if value.kind != pyList {
			return nil
		}
		for i, item := range value.items {
			if err := items.check(item, appendPath(path, strconv.Itoa(i))); err != nil {
				return err
			}
		}
		return nil
	}
}

func maxItemsRule(limit int) schemaRule {
	return func(value pyValue, path []string) *schemaError {
		if value.kind != pyList || len(value.items) <= limit {
			return nil
		}
		return invalid(value, path, "%s is too long", value.repr())
	}
}

func reprList(texts []string) string {
	items := make([]string, len(texts))
	for i, text := range texts {
		items[i] = pythonRepr(text)
	}
	return strings.Join(items, ", ")
}

func appendPath(path []string, name string) []string {
	return append(slices.Clone(path), name)
}

const invalidNameMessage = "An invalid 'name' value was provided. The name must be: " +
	"printable characters. Can not start or end with whitespace."

func nameFormatRule() schemaRule {
	return func(value pyValue, path []string) *schemaError {
		if value.kind != pyString || validNovaName(value.text) {
			return nil
		}
		return &schemaError{path: path, instance: value, cause: invalidNameMessage}
	}
}

func validNovaName(name string) bool {
	if name == "\n" {
		return false
	}
	name = strings.TrimSuffix(name, "\n")
	runes := []rune(name)
	for _, r := range runes {
		if !novaPrintable(r) {
			return false
		}
	}
	if len(runes) == 0 {
		return true
	}
	edge := func(r rune) bool { return novaPrintable(r) && !unicode.Is(unicode.Zs, r) }
	return edge(runes[0]) && edge(runes[len(runes)-1])
}

func novaPrintable(r rune) bool {
	if r >= 0xFFFF {
		return false
	}
	if unicode.In(r, unicode.Cc, unicode.Cf, unicode.Cs, unicode.Co) || !unicode.In(r, unicode.L, unicode.M,
		unicode.N, unicode.P, unicode.S, unicode.Z) {
		return false
	}
	return !unicode.In(r, unicode.Zl, unicode.Zp)
}

var novaDescriptionPattern = textPattern{
	source: "^[" + novaPrintableRange() + "]*$",
	match: func(text string) bool {
		for _, r := range strings.TrimSuffix(text, "\n") {
			if !novaPrintable(r) {
				return false
			}
		}
		return true
	},
}

func novaPrintableRange() string {
	var out strings.Builder
	inRange := false
	var last, lastAdded rune = -1, -1
	for r := rune(0); r < 0xFFFF; r++ {
		if novaPrintable(r) {
			if !inRange {
				out.WriteString(pythonEscape(r))
				lastAdded = r
			}
			inRange = true
		} else {
			if inRange && last != lastAdded {
				out.WriteString("-" + pythonEscape(last))
			}
			inRange = false
		}
		last = r
	}
	if inRange && last != lastAdded {
		out.WriteString("-" + pythonEscape(last))
	}
	return out.String()
}

func pythonEscape(r rune) string {
	if strings.ContainsRune("()[]{}?*+-|^$\\.&~# \t\n\r\v\f", r) {
		return "\\" + string(r)
	}
	return string(r)
}
