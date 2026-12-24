package placement

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/JSYoo5B/sandstack/internal/platform/pythontext"
	"github.com/JSYoo5B/sandstack/internal/platform/uuids"
)

// violation is a failed keyword. Depth counts the steps from the document to
// the value that failed.
type violation struct {
	depth   int
	message string
}

type keyword func(value any) []violation

// schema applies its keywords in the order in which Placement lists them,
// because jsonschema reports the first of the violations nearest to the root.
type schema []keyword

// check returns the message of the violation that jsonschema.validate raises,
// or an empty string.
func (s schema) check(value any) string {
	violations := s.violations(value)
	if len(violations) == 0 {
		return ""
	}
	return slices.MinFunc(violations, func(a, b violation) int { return a.depth - b.depth }).message
}

func (s schema) violations(value any) []violation {
	var found []violation
	for _, check := range s {
		found = append(found, check(value)...)
	}
	return found
}

func fail(format string, args ...any) []violation {
	return []violation{{message: fmt.Sprintf(format, args...)}}
}

func below(violations []violation) []violation {
	for i := range violations {
		violations[i].depth++
	}
	return violations
}

func hasType(value any, name string) bool {
	switch name {
	case "null":
		return value == nil
	case "string":
		_, ok := value.(string)
		return ok
	case "array":
		_, ok := value.([]any)
		return ok
	case "object":
		_, ok := value.(*object)
		return ok
	}
	number, ok := value.(json.Number)
	return ok && (name == "number" || isInteger(number))
}

func typed(names ...string) keyword {
	quoted := make([]string, len(names))
	for i, name := range names {
		quoted[i] = pythontext.Repr(name)
	}
	return func(value any) []violation {
		if slices.ContainsFunc(names, func(name string) bool { return hasType(value, name) }) {
			return nil
		}
		return fail("%s is not of type %s", repr(value), strings.Join(quoted, ", "))
	}
}

type property struct {
	name   string
	schema schema
}

func properties(entries ...property) keyword {
	return onObject(func(value *object) []violation {
		var found []violation
		for _, entry := range entries {
			if value.has(entry.name) {
				found = append(found, below(entry.schema.violations(value.values[entry.name]))...)
			}
		}
		return found
	})
}

func patterned(pattern *regexp.Regexp, member schema) keyword {
	return onObject(func(value *object) []violation {
		var found []violation
		for _, key := range value.keys {
			if pattern.MatchString(key) {
				found = append(found, below(member.violations(value.values[key]))...)
			}
		}
		return found
	})
}

func required(names ...string) keyword {
	return onObject(func(value *object) []violation {
		var found []violation
		for _, name := range names {
			if !value.has(name) {
				found = append(found, fail("%s is a required property", pythontext.Repr(name))...)
			}
		}
		return found
	})
}

// closed refuses keys other than the names and those that match a pattern.
func closed(names []string, patterns ...*regexp.Regexp) keyword {
	return onObject(func(value *object) []violation {
		var extra []string
		for _, key := range slices.Sorted(slices.Values(value.keys)) {
			if !slices.Contains(names, key) &&
				!slices.ContainsFunc(patterns, func(pattern *regexp.Regexp) bool { return pattern.MatchString(key) }) {
				extra = append(extra, pythontext.Repr(key))
			}
		}
		if len(extra) == 0 {
			return nil
		}
		listed := strings.Join(extra, ", ")
		if len(patterns) > 0 {
			quoted := make([]string, len(patterns))
			for i, pattern := range patterns {
				quoted[i] = pythontext.Repr(pattern.String())
			}
			slices.Sort(quoted)
			verb := "do"
			if len(extra) == 1 {
				verb = "does"
			}
			return fail("%s %s not match any of the regexes: %s", listed, verb, strings.Join(quoted, ", "))
		}
		verb := "were"
		if len(extra) == 1 {
			verb = "was"
		}
		return fail("Additional properties are not allowed (%s %s unexpected)", listed, verb)
	})
}

func onObject(check func(*object) []violation) keyword {
	return func(value any) []violation {
		if members, ok := value.(*object); ok {
			return check(members)
		}
		return nil
	}
}

func notEmpty(value any) []violation {
	size := 1
	switch value := value.(type) {
	case *object:
		size = len(value.keys)
	case []any:
		size = len(value)
	case string:
		size = len(value)
	}
	if size > 0 {
		return nil
	}
	return fail("%s should be non-empty", repr(value))
}

func items(member schema) keyword {
	return func(value any) []violation {
		var found []violation
		values, _ := value.([]any)
		for _, item := range values {
			found = append(found, below(member.violations(item))...)
		}
		return found
	}
}

func uniqueItems(value any) []violation {
	values, _ := value.([]any)
	seen := map[string]bool{}
	for _, item := range values {
		if seen[repr(item)] {
			return fail("%s has non-unique elements", repr(value))
		}
		seen[repr(item)] = true
	}
	return nil
}

func minimum(limit int) keyword {
	return func(value any) []violation {
		number, ok := value.(json.Number)
		if actual, _ := number.Float64(); ok && actual < float64(limit) {
			return fail("%s is less than the minimum of %d", repr(value), limit)
		}
		return nil
	}
}

func maximum(limit float64, shown string) keyword {
	return func(value any) []violation {
		number, ok := value.(json.Number)
		if actual, _ := number.Float64(); ok && actual > limit {
			return fail("%s is greater than the maximum of %s", repr(value), shown)
		}
		return nil
	}
}

func onText(check func(string) []violation) keyword {
	return func(value any) []violation {
		if text, ok := value.(string); ok {
			return check(text)
		}
		return nil
	}
}

func maxLength(limit int) keyword {
	return onText(func(text string) []violation {
		if utf8.RuneCountInString(text) > limit {
			return fail("%s is too long", pythontext.Repr(text))
		}
		return nil
	})
}

func matches(pattern *regexp.Regexp) keyword {
	return onText(func(text string) []violation {
		if !pattern.MatchString(text) {
			return fail("%s does not match %s", pythontext.Repr(text), pythontext.Repr(pattern.String()))
		}
		return nil
	})
}

func oneOf(names ...string) keyword {
	return func(value any) []violation {
		quoted := make([]any, len(names))
		for i, name := range names {
			quoted[i] = name
		}
		if text, ok := value.(string); ok && slices.Contains(names, text) {
			return nil
		}
		return fail("%s is not one of %s", repr(value), repr(quoted))
	}
}

// uuidFormat is the format check of request bodies. Placement replaces the one
// of jsonschema with oslo.utils there.
//
// https://github.com/openstack/placement/blob/0f8123b47fc6948164ada868907497d12da890fb/placement/util.py#L32-L42
var uuidFormat = onText(func(text string) []violation {
	if !uuids.IsLike(text) {
		return fail("%s is not a 'uuid'", pythontext.Repr(text))
	}
	return nil
})

// dashedUUIDFormat is the format check of query parameters.
var dashedUUIDFormat = onText(func(text string) []violation {
	if !uuids.IsLike(text) || len(text) < 36 ||
		text[8] != '-' || text[13] != '-' || text[18] != '-' || text[23] != '-' {
		return fail("%s is not a 'uuid'", pythontext.Repr(text))
	}
	return nil
})

func uuidOrNull(value any) []violation {
	switch value.(type) {
	case nil:
		return nil
	case string:
		return uuidFormat(value)
	}
	return fail("%s is not valid under any of the given schemas", repr(value))
}
