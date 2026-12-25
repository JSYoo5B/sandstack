package baremetal

import (
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"math/big"
	"regexp"
	"slices"
	"strings"

	"github.com/JSYoo5B/sandstack/internal/platform/pythontext"
)

type jsonRule struct {
	types            []string
	enum             []string
	pattern          *regexp.Regexp
	minLength        int
	minimum, maximum *big.Float
	required         []string
	dependencies     [][2]string
	requiredLast     bool
	members          map[string]*jsonRule
	closed           bool
	items            *jsonRule
	anyOf, oneOf     []*jsonRule
}

type schemaError struct {
	message    string
	path       []any
	weak       bool
	mismatched bool
	context    []schemaError
}

func (r *jsonRule) errors(value any, path []any) []schemaError {
	matched := slices.ContainsFunc(r.types, func(name string) bool { return isJSONType(value, name) })
	var found []schemaError
	report := func(message string, context []schemaError) {
		found = append(found, schemaError{
			message: message, path: path, weak: context != nil, mismatched: !matched, context: context,
		})
	}
	if len(r.types) > 0 && !matched {
		report(Repr(value)+" is not of type "+pythontext.Repr(r.types[0]), nil)
	}
	if name, _ := value.(string); r.enum != nil && !slices.Contains(r.enum, name) {
		report(Repr(value)+" is not one of "+Repr(r.enum), nil)
	}
	switch value := value.(type) {
	case string:
		if len([]rune(value)) < r.minLength {
			report(Repr(value)+" should be non-empty", nil)
		}
		if r.pattern != nil && !r.pattern.MatchString(value) &&
			!r.pattern.MatchString(strings.TrimSuffix(value, "\n")) {
			report(Repr(value)+" does not match "+pythontext.Repr(r.pattern.String()), nil)
		}
	case json.Number:
		number, valid := new(big.Float).SetString(value.String())
		if valid && r.minimum != nil && number.Cmp(r.minimum) < 0 {
			report(fmt.Sprintf("%s is less than the minimum of %s", Repr(value), r.minimum.String()), nil)
		}
		if valid && r.maximum != nil && number.Cmp(r.maximum) > 0 {
			report(fmt.Sprintf("%s is greater than the maximum of %s", Repr(value), r.maximum.String()), nil)
		}
	case []any:
		for i, item := range value {
			if r.items != nil {
				found = append(found, r.items.errors(item, slices.Concat(path, []any{i}))...)
			}
		}
	case map[string]any:
		missing := func() {
			for _, name := range r.required {
				if _, present := value[name]; !present {
					report(pythontext.Repr(name)+" is a required property", nil)
				}
			}
		}
		if !r.requiredLast {
			missing()
		}
		names := slices.Sorted(maps.Keys(value))
		if r.closed {
			unknown := slices.DeleteFunc(slices.Clone(names), func(name string) bool { return r.members[name] != nil })
			if len(unknown) > 0 {
				report(unexpectedProperties(unknown), nil)
			}
		}
		for _, dependency := range r.dependencies {
			_, given := value[dependency[0]]
			if _, present := value[dependency[1]]; given && !present {
				report(fmt.Sprintf("%s is a dependency of %s",
					pythontext.Repr(dependency[1]), pythontext.Repr(dependency[0])), nil)
			}
		}
		if r.requiredLast {
			missing()
		}
		for _, name := range names {
			if member := r.members[name]; member != nil {
				found = append(found, member.errors(value[name], slices.Concat(path, []any{name}))...)
			}
		}
	}
	for _, union := range [][]*jsonRule{r.anyOf, r.oneOf} {
		var context []schemaError
		valid := len(union) == 0
		for _, branch := range union {
			errors := branch.errors(value, nil)
			valid = valid || len(errors) == 0
			context = append(context, errors...)
		}
		if !valid {
			report(Repr(value)+" is not valid under any of the given schemas", context)
		}
	}
	return found
}

func isJSONType(value any, name string) bool {
	kind := jsonType(value)
	if number, ok := value.(json.Number); ok {
		size, valid := new(big.Float).SetString(number.String())
		return name == "number" || name == "integer" && valid && size.IsInt()
	}
	return kind == name
}

// https://github.com/python-jsonschema/jsonschema/blob/v4.26.0/jsonschema/exceptions.py#L396-L425
func relevance(a, b schemaError) int {
	truth := map[bool]int{true: 1}
	return cmp.Or(
		cmp.Compare(len(b.path), len(a.path)),
		slices.CompareFunc(a.path, b.path, func(x, y any) int {
			if index, ok := x.(int); ok {
				other, _ := y.(int)
				return cmp.Compare(index, other)
			}
			name, _ := x.(string)
			other, _ := y.(string)
			return cmp.Compare(name, other)
		}),
		cmp.Compare(truth[!a.weak], truth[!b.weak]),
		cmp.Compare(truth[a.mismatched], truth[b.mismatched]),
	)
}

// https://github.com/python-jsonschema/jsonschema/blob/v4.26.0/jsonschema/exceptions.py#L440-L490
func bestMatch(errors []schemaError) (schemaError, bool) {
	if len(errors) == 0 {
		return schemaError{}, false
	}
	best := slices.MaxFunc(errors, relevance)
	for len(best.context) > 0 {
		smallest := slices.SortedStableFunc(slices.Values(best.context), relevance)
		if len(smallest) > 1 && relevance(smallest[0], smallest[1]) == 0 {
			break
		}
		best = smallest[0]
	}
	return best, true
}

func (r *jsonRule) message(value any) string {
	best, _ := bestMatch(r.errors(value, nil))
	return best.message
}

// https://github.com/openstack/ironic/blob/7b4423d8930cab69d3837aa4882fd7811dd7bef4/ironic/common/args.py#L224-L241
func (r *jsonRule) refusal(value any) string {
	best, refused := bestMatch(r.errors(value, nil))
	if !refused {
		return ""
	}
	cause := ""
	for current := best; len(current.context) > 0; {
		current, _ = bestMatch(current.context)
		cause = current.message
	}
	if cause != "" {
		return best.message + ". Possible root cause: " + cause
	}
	return best.message
}
