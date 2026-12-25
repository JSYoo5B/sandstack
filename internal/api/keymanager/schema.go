package keymanager

import (
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"math"
	"math/big"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/JSYoo5B/sandstack/internal/platform/pythontext"
)

const maxBodyBytes = 25000

// schema covers the JSON Schema keywords that Barbican's validators use.
type schema struct {
	types    []string
	fields   []field
	required []string
	closed   bool
	items    *schema
	// firstItemOnly validates only the first element of an array.
	firstItemOnly        bool
	minLength, maxLength int
	minimum, maximum     int64
	enum                 []string
	// concealed keeps the value out of violation messages.
	concealed bool
	draft3    bool
}

type field struct {
	name   string
	schema schema
}

type violation struct {
	path     []string
	reason   string
	property *string
}

func text(maxLength int) schema { return schema{types: []string{"string"}, maxLength: maxLength} }

func nullableText(maxLength int) schema {
	return schema{types: []string{"string", "null"}, maxLength: maxLength}
}

func choice(values ...string) schema { return schema{types: []string{"string"}, enum: values} }

func bounded(maxLength int, rules schema) schema {
	rules.maxLength = maxLength
	return rules
}

func object(fields ...field) schema {
	return schema{types: []string{"object"}, fields: fields, concealed: true}
}

// readBody decodes the body, trims the text values and validates the object.
// https://github.com/openstack/barbican/blob/a65b3799cde32cba7aadba1b3dc16861518636e6/barbican/api/__init__.py#L34-L74
func (c *call) readBody(name string, rules schema) (map[string]any, error) {
	data, err := io.ReadAll(io.LimitReader(c.r.Body, maxBodyBytes))
	if err != nil {
		return nil, abort(http.StatusBadRequest, "Malformed JSON")
	}
	// Python refuses invalid UTF-8, which Go's decoder would replace in a payload.
	if !utf8.Valid(data) {
		return nil, abort(http.StatusBadRequest, "Malformed JSON")
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	var body any
	if decoder.Decode(&body) != nil {
		return nil, abort(http.StatusBadRequest, "Malformed JSON")
	}
	if _, err := decoder.Token(); err != io.EOF {
		return nil, abort(http.StatusBadRequest, "Malformed JSON")
	}
	body = trimText(body)
	if err := rules.check(name, body); err != nil {
		return nil, err
	}
	return body.(map[string]any), nil
}

func trimText(value any) any {
	switch value := value.(type) {
	case string:
		return pythontext.TrimSpace(value)
	case []any:
		for i := range value {
			value[i] = trimText(value[i])
		}
	case map[string]any:
		for key := range value {
			value[key] = trimText(value[key])
		}
	}
	return value
}

func (s schema) check(name string, value any) error {
	violations := s.violations(value, nil, nil)
	if len(violations) == 0 {
		return nil
	}
	// https://github.com/python-jsonschema/jsonschema/blob/v4.26.0/jsonschema/exceptions.py#L396-L425
	first := slices.MaxFunc(violations, func(a, b violation) int {
		return cmp.Or(cmp.Compare(len(b.path), len(a.path)), slices.Compare(a.path, b.path))
	})
	return invalidObject(name, first.reason, first.property)
}

// invalidObject reports the property as Python prints it, None included.
func invalidObject(name, reason string, property *string) error {
	return abort(http.StatusBadRequest, fmt.Sprintf(
		"Provided object does not match schema '%s': %s. Invalid property: '%s'", name, reason, textOrNone(property)))
}

func invalidProperty(name, reason, property string) error {
	return invalidObject(name, reason, &property)
}

func (s schema) violations(value any, path []string, property *string) []violation {
	var found []violation
	report := func(format string, args ...any) {
		found = append(found, violation{path: path, reason: fmt.Sprintf(format, args...), property: property})
	}
	if !slices.ContainsFunc(s.types, func(kind string) bool { return hasType(value, kind) }) {
		shown := "The value"
		if !s.concealed {
			shown = pythonRepr(value)
		}
		quoted := make([]string, len(s.types))
		for i, kind := range s.types {
			quoted[i] = pythontext.Repr(kind)
		}
		report("%s is not of type %s", shown, strings.Join(quoted, ", "))
	}
	switch value := value.(type) {
	case string:
		length := utf8.RuneCountInString(value)
		if s.maxLength > 0 && length > s.maxLength {
			report("%s is too long", pythontext.Repr(value))
		}
		if length < s.minLength {
			report("%s should be non-empty", pythontext.Repr(value))
		}
		if s.enum != nil && !slices.Contains(s.enum, value) {
			report("%s is not one of %s", pythontext.Repr(value), reprList(s.enum))
		}
	case json.Number:
		number, ok := new(big.Rat).SetString(value.String())
		if !ok || s.maximum == 0 {
			break
		}
		if number.Cmp(new(big.Rat).SetInt64(s.minimum)) < 0 {
			report("%s is less than the minimum of %d", pythonRepr(value), s.minimum)
		}
		if number.Cmp(new(big.Rat).SetInt64(s.maximum)) > 0 {
			report("%s is greater than the maximum of %d", pythonRepr(value), s.maximum)
		}
	case []any:
		if s.items == nil {
			break
		}
		for i, item := range value {
			if i > 0 && s.firstItemOnly {
				break
			}
			below := append(slices.Clip(path), fmt.Sprintf("%08d", i))
			found = append(found, s.items.violations(item, below, property)...)
		}
	case map[string]any:
		for _, field := range s.fields {
			member, ok := value[field.name]
			if !ok {
				continue
			}
			named := property
			if named == nil {
				named = &field.name
			}
			below := append(slices.Clip(path), field.name)
			found = append(found, field.schema.violations(member, below, named)...)
		}
		for _, name := range s.required {
			if _, ok := value[name]; !ok {
				report("%s is a required property", pythontext.Repr(name))
				if s.draft3 {
					missing := &found[len(found)-1]
					missing.path, missing.property = append(slices.Clip(path), name), &name
				}
			}
		}
		if s.closed {
			if unknown := s.unknownNames(value); len(unknown) == 1 {
				report("Additional properties are not allowed (%s was unexpected)", unknown[0])
			} else if len(unknown) > 1 {
				report("Additional properties are not allowed (%s were unexpected)", strings.Join(unknown, ", "))
			}
		}
	}
	return found
}

func (s schema) unknownNames(value map[string]any) []string {
	var unknown []string
	for _, name := range slices.Sorted(maps.Keys(value)) {
		if !slices.ContainsFunc(s.fields, func(field field) bool { return field.name == name }) {
			unknown = append(unknown, pythontext.Repr(name))
		}
	}
	return unknown
}

func hasType(value any, kind string) bool {
	switch value := value.(type) {
	case nil:
		return kind == "null"
	case bool:
		return kind == "boolean"
	case string:
		return kind == "string"
	case json.Number:
		return kind == "number" || (kind == "integer" && isInteger(value))
	case []any:
		return kind == "array"
	case map[string]any:
		return kind == "object"
	}
	return false
}

func isInteger(number json.Number) bool {
	if !strings.ContainsAny(number.String(), ".eE") {
		return true
	}
	value, err := number.Float64()
	return err == nil && value == math.Trunc(value)
}

func pythonRepr(value any) string {
	switch value := value.(type) {
	case nil:
		return "None"
	case bool:
		if value {
			return "True"
		}
		return "False"
	case string:
		return pythontext.Repr(value)
	case json.Number:
		return pythontext.NumberRepr(value)
	case []any:
		items := make([]string, len(value))
		for i, item := range value {
			items[i] = pythonRepr(item)
		}
		return "[" + strings.Join(items, ", ") + "]"
	case map[string]any:
		items := make([]string, 0, len(value))
		for _, key := range slices.Sorted(maps.Keys(value)) {
			items = append(items, pythontext.Repr(key)+": "+pythonRepr(value[key]))
		}
		return "{" + strings.Join(items, ", ") + "}"
	}
	return fmt.Sprint(value)
}

func optionalText(body map[string]any, name string) *string {
	value, ok := body[name].(string)
	if !ok {
		return nil
	}
	return &value
}

func textValue(body map[string]any, name string) string {
	value, _ := body[name].(string)
	return value
}

// integerValue reads a number that the schema has bounded.
func integerValue(body map[string]any, name string) *int {
	number, ok := body[name].(json.Number)
	if !ok {
		return nil
	}
	if value, err := strconv.Atoi(number.String()); err == nil {
		return &value
	}
	float, err := number.Float64()
	if err != nil {
		return nil
	}
	value := int(float)
	return &value
}
