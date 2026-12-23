package identity

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"

	appidentity "github.com/JSYoo5B/sandstack/internal/app/identity"
)

var (
	stringSchema       = pyDict{{"type", "string"}}
	idOrNameProperties = pyDict{{"id", stringSchema}, {"name", stringSchema}}
	namedSchema        = pyDict{{"type", "object"}, {"properties", idOrNameProperties}}

	// Keystone's auth schema, in its declaration order for error rendering.
	// Source: keystone/auth/schema.py at f6ee80e153b7309b04bca598846431fe9c4a7249.
	tokenIssueSchema = pyDict{
		{"type", "object"},
		{"properties", pyDict{
			{"identity", pyDict{
				{"type", "object"},
				{"properties", pyDict{
					{"methods", pyDict{{"type", "array"}, {"items", stringSchema}}},
					{"password", pyDict{
						{"type", "object"},
						{"properties", pyDict{{"user", pyDict{
							{"type", "object"},
							{"properties", pyDict{
								{"id", stringSchema},
								{"name", stringSchema},
								{"password", stringSchema},
								{"domain", namedSchema},
							}},
						}}}},
					}},
					{"token", pyDict{
						{"type", "object"},
						{"properties", pyDict{{"id", stringSchema}}},
						{"required", []any{"id"}},
					}},
				}},
				{"required", []any{"methods"}},
			}},
			{"scope", pyDict{
				{"type", []any{"object", "string"}},
				{"properties", pyDict{
					{"project", pyDict{
						{"type", "object"},
						{"properties", pyDict{
							{"name", stringSchema},
							{"id", stringSchema},
							{"domain", namedSchema},
						}},
					}},
					{"domain", namedSchema},
					{"OS-TRUST:trust", pyDict{{"type", "object"}, {"properties", pyDict{{"id", stringSchema}}}}},
					{"system", pyDict{
						{"type", "object"},
						{"properties", pyDict{{"all", pyDict{{"type", "boolean"}, {"enum", []any{true, false}}}}}},
					}},
				}},
			}},
		}},
		{"required", []any{"identity"}},
	}
)

type draftError struct {
	path, schemaPath []any
	keyword, message string
	schema           pyDict
	instance         any
	offType          bool
}

// validateTokenIssue reports the error jsonschema's best_match would pick:
// the shallowest instance path, then the greatest path among siblings, then an
// error whose instance does not already match the declared type.
func validateTokenIssue(auth any) error {
	var found []draftError
	collectDraftErrors(tokenIssueSchema, auth, nil, nil, &found)
	if len(found) == 0 {
		return nil
	}
	best := found[0]
	for _, candidate := range found[1:] {
		if compareRelevance(candidate, best) > 0 {
			best = candidate
		}
	}
	message := best.message + "\n\nFailed validating " + pythonRepr(best.keyword) + " in schema" +
		formatIndexes(best.schemaPath) + ":\n    " + pformatIndented(best.schema) +
		"\n\nOn instance" + formatIndexes(best.path) + ":\n    " + pformatIndented(best.instance)
	if len(best.path) > 0 {
		parts := make([]string, len(best.path))
		for i, part := range best.path {
			parts[i] = fmt.Sprint(part)
		}
		message = "Invalid input for field '" + strings.Join(parts, "/") + "': " + message
	}
	return appidentity.ValidationError{Message: message}
}

func compareRelevance(left, right draftError) int {
	if order := cmp.Compare(len(right.path), len(left.path)); order != 0 {
		return order
	}
	for i := range left.path {
		if order := cmp.Compare(fmt.Sprint(left.path[i]), fmt.Sprint(right.path[i])); order != 0 {
			return order
		}
	}
	switch {
	case left.offType == right.offType:
		return 0
	case left.offType:
		return 1
	}
	return -1
}

func formatIndexes(path []any) string {
	var out strings.Builder
	for _, part := range path {
		if index, ok := part.(int); ok {
			out.WriteString("[" + strconv.Itoa(index) + "]")
		} else {
			out.WriteString("[" + pythonRepr(part) + "]")
		}
	}
	return out.String()
}

func collectDraftErrors(definition pyDict, instance any, path, schemaPath []any, found *[]draftError) {
	var kinds []string
	switch declared, _ := definition.get("type"); value := declared.(type) {
	case string:
		kinds = []string{value}
	case []any:
		for _, kind := range value {
			kinds = append(kinds, kind.(string))
		}
	}
	isOfType := func(kind string) bool {
		if kind == "object" {
			_, ok := instance.(pyDict)
			return ok
		}
		return isType(instance, kind)
	}
	offType := !slices.ContainsFunc(kinds, isOfType)
	fail := func(keyword, message string) {
		*found = append(*found, draftError{
			path: path, schemaPath: schemaPath, keyword: keyword, message: message,
			schema: definition, instance: instance, offType: offType,
		})
	}
	for _, keyword := range definition {
		switch keyword.key {
		case "type":
			if offType {
				quoted := make([]string, len(kinds))
				for i, kind := range kinds {
					quoted[i] = pythonRepr(kind)
				}
				fail("type", pyRepr(instance)+" is not of type "+strings.Join(quoted, ", "))
			}
		case "enum":
			if allowed := keyword.value.([]any); !slices.ContainsFunc(allowed, func(value any) bool {
				flag, ok := instance.(bool)
				return ok && flag == value
			}) {
				fail("enum", pyRepr(instance)+" is not one of "+pyRepr(allowed))
			}
		case "items":
			if items, ok := instance.([]any); ok {
				for i, item := range items {
					collectDraftErrors(keyword.value.(pyDict), item,
						append(slices.Clone(path), i),
						append(slices.Clone(schemaPath), "items"), found)
				}
			}
		case "properties":
			if members, ok := instance.(pyDict); ok {
				for _, property := range keyword.value.(pyDict) {
					if value, present := members.get(property.key); present {
						collectDraftErrors(property.value.(pyDict), value,
							append(slices.Clone(path), property.key),
							append(slices.Clone(schemaPath), "properties", property.key), found)
					}
				}
			}
		case "required":
			if members, ok := instance.(pyDict); ok {
				for _, name := range keyword.value.([]any) {
					if _, present := members.get(name.(string)); !present {
						fail("required", pythonRepr(name)+" is a required property")
					}
				}
			}
		}
	}
}

func orderedInstance(value any) any {
	switch typed := value.(type) {
	case *object:
		dict := make(pyDict, len(typed.keys))
		for i, key := range typed.keys {
			dict[i] = pyItem{key: key, value: orderedInstance(typed.values[key])}
		}
		return dict
	case []any:
		items := make([]any, len(typed))
		for i, item := range typed {
			items[i] = orderedInstance(item)
		}
		return items
	}
	return value
}
