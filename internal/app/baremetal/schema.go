package baremetal

import (
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/JSYoo5B/sandstack/internal/platform/pythontext"
)

// property is the part of a JSON schema that Ironic's request bodies use.
// The messages are those of the Python jsonschema package.
type property struct {
	types     []string
	minLength int
	maxLength int
	enum      []string
	pattern   *regexp.Regexp
	minimum   bool
	check     func(value any) string
}

type objectSchema struct {
	properties map[string]property
	required   []string
	open       bool
	between    func(map[string]any) string
}

var (
	textField         = property{types: []string{"string"}}
	nullableText      = property{types: []string{"string", "null"}}
	nullableBoolean   = property{types: []string{"string", "boolean", "null"}}
	nullableObject    = property{types: []string{"object", "null"}}
	booleanField      = property{types: []string{"boolean"}}
	digits            = regexp.MustCompile(`^[0-9]+$`)
	unquotedJSONTypes = map[bool]string{true: "integer", false: "number"}
)

func jsonType(value any) string {
	switch value := value.(type) {
	case nil:
		return "null"
	case bool:
		return "boolean"
	case string:
		return "string"
	case json.Number:
		return unquotedJSONTypes[!strings.ContainsAny(value.String(), ".eE")]
	case []any:
		return "array"
	default:
		return "object"
	}
}

func (p property) refusal(value any) string {
	kind := jsonType(value)
	if len(p.types) > 0 && !slices.Contains(p.types, kind) {
		quoted := make([]string, len(p.types))
		for i, name := range p.types {
			quoted[i] = pythontext.Repr(name)
		}
		return fmt.Sprintf("%s is not of type %s", Repr(value), strings.Join(quoted, ", "))
	}
	if given, ok := value.(string); ok {
		length := len([]rune(given))
		switch {
		case p.enum != nil && !slices.Contains(p.enum, given):
			return fmt.Sprintf("%s is not one of %s", Repr(value), Repr(p.enum))
		case length < p.minLength && p.minLength == 1:
			return Repr(value) + " should be non-empty"
		case length < p.minLength:
			return Repr(value) + " is too short"
		case p.maxLength > 0 && length > p.maxLength:
			return Repr(value) + " is too long"
		case p.pattern != nil && !p.pattern.MatchString(given):
			return fmt.Sprintf("%s does not match %s", Repr(value), pythontext.Repr(p.pattern.String()))
		}
	}
	if number, ok := value.(json.Number); ok && p.minimum && strings.HasPrefix(number.String(), "-") {
		return fmt.Sprintf("%s is less than the minimum of 0", number)
	}
	if p.check != nil {
		return p.check(value)
	}
	return ""
}

func (s objectSchema) refusal(value any) string {
	if message := s.objectRefusal(value); message != "" {
		return message
	}
	document := value.(map[string]any)
	for _, name := range slices.Sorted(maps.Keys(document)) {
		if message := s.properties[name].refusal(document[name]); message != "" {
			return message
		}
	}
	return ""
}

func (s objectSchema) firstRefusal(value any, order ...string) string {
	if document, ok := value.(map[string]any); ok {
		if message := s.memberRefusal(document, order); message != "" {
			return message
		}
	}
	return s.objectRefusal(value)
}

func (s objectSchema) memberRefusal(document map[string]any, order []string) string {
	for _, name := range order {
		if given, present := document[name]; present {
			if message := s.properties[name].refusal(given); message != "" {
				return message
			}
		}
	}
	return ""
}

// https://github.com/python-jsonschema/jsonschema/blob/v4.26.0/jsonschema/exceptions.py#L396-L425
func (s objectSchema) bestRefusal(value any) string {
	if message := s.objectRefusal(value); message != "" {
		return message
	}
	document := value.(map[string]any)
	var inItem string
	for _, name := range slices.Backward(slices.Sorted(maps.Keys(document))) {
		message := s.properties[name].refusal(document[name])
		if message == "" {
			continue
		}
		_, isList := document[name].([]any)
		if !isList || !slices.Contains(s.properties[name].types, "array") {
			return message
		}
		inItem = cmp.Or(inItem, message)
	}
	return inItem
}

func (s objectSchema) objectRefusal(value any) string {
	document, ok := value.(map[string]any)
	if !ok {
		return fmt.Sprintf("%s is not of type 'object'", Repr(value))
	}
	for _, name := range s.required {
		if _, present := document[name]; !present {
			return fmt.Sprintf("%s is a required property", pythontext.Repr(name))
		}
	}
	names := slices.Sorted(maps.Keys(document))
	if !s.open {
		var unexpected []string
		for _, name := range names {
			if _, known := s.properties[name]; !known {
				unexpected = append(unexpected, name)
			}
		}
		if len(unexpected) > 0 {
			return unexpectedProperties(unexpected)
		}
	}
	if s.between != nil {
		if message := s.between(document); message != "" {
			return message
		}
	}
	return ""
}

func unexpectedProperties(names []string) string {
	quoted := make([]string, len(names))
	for i, name := range names {
		quoted[i] = pythontext.Repr(name)
	}
	verb := "was"
	if len(names) > 1 {
		verb = "were"
	}
	return fmt.Sprintf("Additional properties are not allowed (%s %s unexpected)", strings.Join(quoted, ", "), verb)
}

// check refuses a body as args.schema does.
func (s objectSchema) check(name string, value any) error {
	if message := s.bestRefusal(value); message != "" {
		return invalid("Schema error for %s: %s", name, message)
	}
	return nil
}

func withFields(schema objectSchema, added map[string]property) objectSchema {
	merged := maps.Clone(schema.properties)
	maps.Copy(merged, added)
	return objectSchema{properties: merged, required: schema.required, open: schema.open, between: schema.between}
}
