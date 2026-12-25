package placement

import (
	"cmp"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/JSYoo5B/sandstack/internal/platform/pythontext"
	"github.com/JSYoo5B/sandstack/internal/platform/uuids"
)

type violation struct {
	message          string
	keyword          string
	schema           schema
	instance         any
	path, schemaPath []any
	rank             []any
	detached         bool
}

type keyword struct {
	name  string
	value any
	check func(value any) []violation
}

type schema []keyword

// check returns the message of the violation that jsonschema.validate raises,
// or an empty string.
func (s schema) check(value any) string {
	violations := s.violations(value)
	if len(violations) == 0 {
		return ""
	}
	best := slices.MaxFunc(violations, func(a, b violation) int {
		return cmp.Or(cmp.Compare(len(b.rank), len(a.rank)), slices.CompareFunc(a.rank, b.rank, comparePathParts))
	})
	return best.message + "\n\nFailed validating " + pythontext.Repr(best.keyword) + " in schema" +
		indexes(best.schemaPath) + ":\n    " + indented(best.schema.dict()) +
		"\n\nOn instance" + indexes(best.path) + ":\n    " + indented(ordered(best.instance))
}

func comparePathParts(a, b any) int {
	if name, ok := a.(string); ok {
		other, _ := b.(string)
		return cmp.Compare(name, other)
	}
	index, _ := a.(int)
	other, _ := b.(int)
	return cmp.Compare(index, other)
}

func (s schema) violations(value any) []violation {
	var found []violation
	for _, keyword := range s {
		if keyword.check == nil {
			continue
		}
		for _, failed := range keyword.check(value) {
			if failed.keyword == "" {
				failed.keyword, failed.schema, failed.instance = keyword.name, s, value
			}
			found = append(found, failed)
		}
	}
	return found
}

func (s schema) dict() pythontext.Dict {
	var dict pythontext.Dict
	for _, keyword := range s {
		if keyword.name != "" {
			dict = append(dict, pythontext.Entry{Key: keyword.name, Value: keyword.value})
		}
	}
	return dict
}

func ordered(value any) any {
	switch value := value.(type) {
	case *object:
		dict := make(pythontext.Dict, len(value.keys))
		for i, key := range value.keys {
			dict[i] = pythontext.Entry{Key: key, Value: ordered(value.values[key])}
		}
		return dict
	case []any:
		items := make([]any, len(value))
		for i, item := range value {
			items[i] = ordered(item)
		}
		return items
	}
	return value
}

func indented(value any) string {
	return strings.ReplaceAll(pythontext.Printer{Leaf: repr}.Format(value), "\n", "\n    ")
}

func indexes(path []any) string {
	var out strings.Builder
	for _, part := range path {
		if index, ok := part.(int); ok {
			fmt.Fprintf(&out, "[%d]", index)
		} else {
			fmt.Fprintf(&out, "[%s]", repr(part))
		}
	}
	return out.String()
}

func fail(format string, args ...any) []violation {
	return []violation{{message: fmt.Sprintf(format, args...)}}
}

func below(violations []violation, instance any, schemaPath ...any) []violation {
	for i := range violations {
		violations[i].rank = append([]any{instance}, violations[i].rank...)
		if violations[i].detached {
			continue
		}
		violations[i].path = append([]any{instance}, violations[i].path...)
		violations[i].schemaPath = append(slices.Clone(schemaPath), violations[i].schemaPath...)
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
	listed := make([]any, len(names))
	for i, name := range names {
		quoted[i] = pythontext.Repr(name)
		listed[i] = name
	}
	var declared any = listed
	if len(names) == 1 {
		declared = names[0]
	}
	return keyword{"type", declared, func(value any) []violation {
		if slices.ContainsFunc(names, func(name string) bool { return hasType(value, name) }) {
			return nil
		}
		return fail("%s is not of type %s", repr(value), strings.Join(quoted, ", "))
	}}
}

func typedList(name string) keyword {
	listed := typed(name)
	listed.value = []any{name}
	return listed
}

type property struct {
	name   string
	schema schema
}

func properties(entries ...property) keyword {
	members := make(pythontext.Dict, len(entries))
	for i, entry := range entries {
		members[i] = pythontext.Entry{Key: entry.name, Value: entry.schema.dict()}
	}
	return onObject("properties", members, func(value *object) []violation {
		var found []violation
		for _, entry := range entries {
			if value.has(entry.name) {
				failed := entry.schema.violations(value.values[entry.name])
				found = append(found, below(failed, entry.name, "properties", entry.name)...)
			}
		}
		return found
	})
}

func written(pattern *regexp.Regexp) string {
	return strings.ReplaceAll(pattern.String(), `\n?$`, "$")
}

func patterned(pattern *regexp.Regexp, member schema) keyword {
	members := pythontext.Dict{{Key: written(pattern), Value: member.dict()}}
	return onObject("patternProperties", members, func(value *object) []violation {
		var found []violation
		for _, key := range value.keys {
			if pattern.MatchString(key) {
				failed := member.violations(value.values[key])
				found = append(found, below(failed, key, "patternProperties", written(pattern))...)
			}
		}
		return found
	})
}

func patternedText(patterns []*regexp.Regexp) keyword {
	members := make(pythontext.Dict, len(patterns))
	for i, pattern := range patterns {
		members[i] = pythontext.Entry{Key: written(pattern), Value: pythontext.Dict{{Key: "type", Value: "string"}}}
	}
	return keyword{name: "patternProperties", value: members}
}

func required(names ...string) keyword {
	listed := make([]any, len(names))
	for i, name := range names {
		listed[i] = name
	}
	declared := onObject("required", listed, func(value *object) []violation {
		var found []violation
		for _, name := range names {
			if !value.has(name) {
				found = append(found, fail("%s is a required property", pythontext.Repr(name))...)
			}
		}
		return found
	})
	if len(names) == 0 {
		declared.name = ""
	}
	return declared
}

// closed refuses keys other than the names and those that match a pattern.
func closed(names []string, patterns ...*regexp.Regexp) keyword {
	return onObject("additionalProperties", false, func(value *object) []violation {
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
				quoted[i] = pythontext.Repr(written(pattern))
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

func onObject(name string, declared any, check func(*object) []violation) keyword {
	return keyword{name, declared, func(value any) []violation {
		if members, ok := value.(*object); ok {
			return check(members)
		}
		return nil
	}}
}

func atLeast(name string, least int) keyword {
	return keyword{name, least, func(value any) []violation {
		size := least
		switch value := value.(type) {
		case *object:
			if name == "minProperties" {
				size = len(value.keys)
			}
		case []any:
			if name == "minItems" {
				size = len(value)
			}
		case string:
			if name == "minLength" {
				size = utf8.RuneCountInString(value)
			}
		}
		if size >= least {
			return nil
		}
		return fail("%s should be non-empty", repr(value))
	}}
}

func items(member schema) keyword {
	return keyword{"items", member.dict(), func(value any) []violation {
		var found []violation
		values, _ := value.([]any)
		for i, item := range values {
			found = append(found, below(member.violations(item), i, "items")...)
		}
		return found
	}}
}

var uniqueItems = keyword{"uniqueItems", true, func(value any) []violation {
	values, _ := value.([]any)
	seen := map[string]bool{}
	for _, item := range values {
		if seen[repr(item)] {
			return fail("%s has non-unique elements", repr(value))
		}
		seen[repr(item)] = true
	}
	return nil
}}

func minimum(limit int) keyword {
	return keyword{"minimum", limit, func(value any) []violation {
		number, ok := value.(json.Number)
		if actual, _ := number.Float64(); ok && actual < float64(limit) {
			return fail("%s is less than the minimum of %d", repr(value), limit)
		}
		return nil
	}}
}

func maximum(declared any, limit float64, shown string) keyword {
	return keyword{"maximum", declared, func(value any) []violation {
		number, ok := value.(json.Number)
		if actual, _ := number.Float64(); ok && actual > limit {
			return fail("%s is greater than the maximum of %s", repr(value), shown)
		}
		return nil
	}}
}

func onText(name string, declared any, check func(string) []violation) keyword {
	return keyword{name, declared, func(value any) []violation {
		if text, ok := value.(string); ok {
			return check(text)
		}
		return nil
	}}
}

func maxLength(limit int) keyword {
	return onText("maxLength", limit, func(text string) []violation {
		if utf8.RuneCountInString(text) > limit {
			return fail("%s is too long", pythontext.Repr(text))
		}
		return nil
	})
}

func matches(pattern *regexp.Regexp) keyword {
	return onText("pattern", written(pattern), func(text string) []violation {
		if !pattern.MatchString(text) {
			return fail("%s does not match %s", pythontext.Repr(text), pythontext.Repr(written(pattern)))
		}
		return nil
	})
}

func oneOf(names ...string) keyword {
	quoted := make([]any, len(names))
	for i, name := range names {
		quoted[i] = name
	}
	return keyword{"enum", quoted, func(value any) []violation {
		if text, ok := value.(string); ok && slices.Contains(names, text) {
			return nil
		}
		return fail("%s is not one of %s", repr(value), repr(quoted))
	}}
}

// uuidFormat is the format check of request bodies. Placement replaces the one
// of jsonschema with oslo.utils there.
//
// https://github.com/openstack/placement/blob/0f8123b47fc6948164ada868907497d12da890fb/placement/util.py#L32-L42
var uuidFormat = onText("format", "uuid", func(text string) []violation {
	if !uuids.IsLike(text) {
		return fail("%s is not a 'uuid'", pythontext.Repr(text))
	}
	return nil
})

// dashedUUIDFormat is the format check of query parameters.
var dashedUUIDFormat = onText("format", "uuid", func(text string) []violation {
	if !uuids.IsLike(text) || len(text) < 36 ||
		text[8] != '-' || text[13] != '-' || text[18] != '-' || text[23] != '-' {
		return fail("%s is not a 'uuid'", pythontext.Repr(text))
	}
	return nil
})

var uuidOrNull = keyword{
	"anyOf",
	[]any{schema{typed("string"), uuidFormat}.dict(), schema{typed("null")}.dict()},
	func(value any) []violation {
		switch value.(type) {
		case nil:
			return nil
		case string:
			branch := schema{typed("string"), uuidFormat}
			failed := branch.violations(value)
			for i := range failed {
				failed[i].detached, failed[i].schemaPath = true, []any{json.Number("0")}
			}
			return failed
		}
		return fail("%s is not valid under any of the given schemas", repr(value))
	},
}
