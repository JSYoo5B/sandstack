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

// jsonRule is a schema of which every error matters, since jsonschema picks the
// message from the whole tree of them.
type jsonRule struct {
	types            []string
	enum             []string
	pattern          *regexp.Regexp
	minimum, maximum *big.Float
	required         []string
	members          map[string]*jsonRule
	closed           bool
	items            *jsonRule
	anyOf, oneOf     []*jsonRule
}

type schemaError struct {
	message string
	// path leads from the value of the enclosing anyOf or oneOf.
	path []any
	// weak marks anyOf and oneOf.
	weak bool
	// mismatched marks a schema that names no type of the value.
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
		// Python's "$" also matches before a final newline.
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
		for _, name := range r.required {
			if _, present := value[name]; !present {
				report(pythontext.Repr(name)+" is a required property", nil)
			}
		}
		if r.closed && len(value) > 0 {
			report(unexpectedProperties(slices.Sorted(maps.Keys(value))), nil)
		}
		for _, name := range slices.Sorted(maps.Keys(value)) {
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

// relevance orders errors as jsonschema does: the first one is the deepest.
//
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

// bestMatch takes the most relevant error, and goes down into an anyOf or oneOf
// as long as one error there is less relevant than all others.
//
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

// rootCause is the message that args.py adds to one of an anyOf or oneOf.
func (e schemaError) rootCause() string {
	cause := ""
	for len(e.context) > 0 {
		e, _ = bestMatch(e.context)
		cause = e.message
	}
	return cause
}
