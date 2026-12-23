package volume

import (
	"bytes"
	"encoding/json"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/JSYoo5B/sandstack/internal/platform/pythontext"
)

type jsonKind int

const (
	kindNull jsonKind = iota
	kindBoolean
	kindNumber
	kindString
	kindArray
	kindObject
)

var jsonKindNames = map[jsonKind]string{
	kindNull: "null", kindBoolean: "boolean", kindNumber: "number",
	kindString: "string", kindArray: "array", kindObject: "object",
}

type jsonValue struct {
	raw    json.RawMessage
	kind   jsonKind
	keys   []string
	fields map[string]*jsonValue
	items  []*jsonValue
	text   string
	flag   bool
}

func (v *jsonValue) isType(name string) bool {
	if name == "integer" {
		return v.kind == kindNumber && !bytes.ContainsAny(v.raw, ".eE")
	}
	return jsonKindNames[v.kind] == name
}

func decodeJSONValue(data []byte) (*jsonValue, bool) {
	if !utf8.Valid(data) || !json.Valid(data) {
		return nil, false
	}
	return decodeValidJSON(bytes.TrimSpace(data))
}

func decodeValidJSON(raw []byte) (*jsonValue, bool) {
	value := &jsonValue{raw: raw}
	switch raw[0] {
	case '{':
		value.kind = kindObject
		value.fields = map[string]*jsonValue{}
		decoder := json.NewDecoder(bytes.NewReader(raw))
		_, _ = decoder.Token()
		for decoder.More() {
			token, _ := decoder.Token()
			key, _ := token.(string)
			var member json.RawMessage
			if decoder.Decode(&member) != nil {
				return nil, false
			}
			child, ok := decodeValidJSON(bytes.TrimSpace(member))
			if !ok {
				return nil, false
			}
			if _, seen := value.fields[key]; !seen {
				value.keys = append(value.keys, key)
			}
			value.fields[key] = child
		}
	case '[':
		value.kind = kindArray
		var members []json.RawMessage
		if json.Unmarshal(raw, &members) != nil {
			return nil, false
		}
		for _, member := range members {
			child, ok := decodeValidJSON(bytes.TrimSpace(member))
			if !ok {
				return nil, false
			}
			value.items = append(value.items, child)
		}
	case '"':
		value.kind = kindString
		if json.Unmarshal(raw, &value.text) != nil {
			return nil, false
		}
	case 't', 'f':
		value.kind = kindBoolean
		value.flag = raw[0] == 't'
	case 'n':
		value.kind = kindNull
	default:
		value.kind = kindNumber
	}
	return value, true
}

type schemaFault struct {
	message  string
	field    string
	hasField bool
	value    *jsonValue
	direct   bool
}

func (f *schemaFault) String() string {
	switch {
	case f.direct:
		return f.message
	case f.hasField:
		return "Invalid input for field/attribute " + f.field + ". Value: " + pythonText(f.value.raw) + ". " + f.message
	default:
		return f.message
	}
}

type schemaNode struct {
	value    *jsonValue
	field    string
	hasField bool
}

func (n schemaNode) fault(message string) *schemaFault {
	return &schemaFault{message: message, field: n.field, hasField: n.hasField, value: n.value}
}

func (n schemaNode) child(field string, value *jsonValue) schemaNode {
	return schemaNode{value: value, field: field, hasField: true}
}

func (n schemaNode) repr() string { return pythonRepr(n.value.raw) }

type schemaKeyword func(schemaNode) *schemaFault

type jsonSchema []schemaKeyword

func (s jsonSchema) validate(value *jsonValue) *schemaFault {
	return s.check(schemaNode{value: value})
}

func (s jsonSchema) check(node schemaNode) *schemaFault {
	for _, keyword := range s {
		if fault := keyword(node); fault != nil {
			return fault
		}
	}
	return nil
}

func schemaOf(keywords ...schemaKeyword) jsonSchema { return keywords }

func directFault(message string) *schemaFault {
	return &schemaFault{message: message, direct: true}
}

func typeIs(types ...string) schemaKeyword {
	return func(node schemaNode) *schemaFault {
		if slices.ContainsFunc(types, node.value.isType) {
			return nil
		}
		return node.fault(node.repr() + " is not of type " + quotedList(types))
	}
}

func minLength(limit int) schemaKeyword {
	return func(node schemaNode) *schemaFault {
		if node.value.kind != kindString || utf8.RuneCountInString(node.value.text) >= limit {
			return nil
		}
		if limit == 1 {
			return node.fault(node.repr() + " should be non-empty")
		}
		return node.fault(node.repr() + " is too short")
	}
}

func maxLength(limit int) schemaKeyword {
	return func(node schemaNode) *schemaFault {
		if node.value.kind != kindString || utf8.RuneCountInString(node.value.text) <= limit {
			return nil
		}
		return node.fault(node.repr() + " is too long")
	}
}

func matchesPattern(source string, pattern *regexp.Regexp) schemaKeyword {
	return func(node schemaNode) *schemaFault {
		if node.value.kind != kindString || pattern.MatchString(node.value.text) {
			return nil
		}
		return node.fault(node.repr() + " does not match " + pythontext.Quote(source))
	}
}

type formatCheck func(schemaNode) (bool, *schemaFault)

func formatIs(name string, check formatCheck) schemaKeyword {
	return func(node schemaNode) *schemaFault {
		valid, fault := check(node)
		if fault != nil {
			return fault
		}
		if valid {
			return nil
		}
		return node.fault(node.repr() + " is not a " + pythontext.Quote(name))
	}
}

func enumOf(repr string, allowed func(*jsonValue) bool) schemaKeyword {
	return func(node schemaNode) *schemaFault {
		if allowed(node.value) {
			return nil
		}
		return node.fault(node.repr() + " is not one of " + repr)
	}
}

func stringEnum(values ...string) schemaKeyword {
	return enumOf("["+quotedList(values)+"]", func(value *jsonValue) bool {
		return value.kind == kindString && slices.Contains(values, value.text)
	})
}

func oneOf(schemas ...jsonSchema) schemaKeyword {
	return func(node schemaNode) *schemaFault {
		for _, schema := range schemas {
			if schema.check(node) == nil {
				return nil
			}
		}
		return node.fault(node.repr() + " is not valid under any of the given schemas")
	}
}

type schemaProperty struct {
	name   string
	schema jsonSchema
}

func property(name string, schema jsonSchema) schemaProperty {
	return schemaProperty{name: name, schema: schema}
}

func closedObject(props []schemaProperty, rules ...schemaKeyword) jsonSchema {
	names := make([]string, len(props))
	for i, prop := range props {
		names[i] = prop.name
	}
	keywords := schemaOf(typeIs("object"), properties(props...))
	keywords = append(keywords, rules...)
	return append(keywords, noAdditionalProperties(names))
}

func properties(props ...schemaProperty) schemaKeyword {
	return func(node schemaNode) *schemaFault {
		if node.value.kind != kindObject {
			return nil
		}
		for _, prop := range props {
			value, present := node.value.fields[prop.name]
			if !present || prop.schema == nil {
				continue
			}
			if fault := prop.schema.check(node.child(prop.name, value)); fault != nil {
				return fault
			}
		}
		return nil
	}
}

type schemaPattern struct {
	text    string
	pattern *regexp.Regexp
	schema  jsonSchema
}

func patternProperties(patterns ...schemaPattern) schemaKeyword {
	return func(node schemaNode) *schemaFault {
		if node.value.kind != kindObject {
			return nil
		}
		for _, pattern := range patterns {
			for _, key := range node.value.keys {
				if !pattern.pattern.MatchString(key) {
					continue
				}
				if fault := pattern.schema.check(node.child(key, node.value.fields[key])); fault != nil {
					return fault
				}
			}
		}
		return nil
	}
}

func required(names ...string) schemaKeyword {
	return func(node schemaNode) *schemaFault {
		if node.value.kind != kindObject {
			return nil
		}
		for _, name := range names {
			if _, present := node.value.fields[name]; !present {
				return node.fault(pythontext.Quote(name) + " is a required property")
			}
		}
		return nil
	}
}

func noAdditionalProperties(names []string, patterns ...schemaPattern) schemaKeyword {
	return func(node schemaNode) *schemaFault {
		if node.value.kind != kindObject {
			return nil
		}
		var extras []string
		for _, key := range node.value.keys {
			matched := slices.Contains(names, key) || slices.ContainsFunc(patterns, func(pattern schemaPattern) bool {
				return pattern.pattern.MatchString(key)
			})
			if !matched {
				extras = append(extras, key)
			}
		}
		if len(extras) == 0 {
			return nil
		}
		if len(patterns) == 0 {
			return node.fault(additionalPropertiesMessage(extras))
		}
		slices.Sort(extras)
		verb := "does"
		if len(extras) > 1 {
			verb = "do"
		}
		texts := make([]string, len(patterns))
		for i, pattern := range patterns {
			texts[i] = pythontext.Quote(pattern.text)
		}
		slices.Sort(texts)
		return node.fault(quotedList(extras) + " " + verb + " not match any of the regexes: " +
			strings.Join(texts, ", "))
	}
}

func additionalPropertiesMessage(extras []string) string {
	sorted := slices.Clone(extras)
	slices.Sort(sorted)
	sorted = slices.Compact(sorted)
	verb := "was"
	if len(sorted) > 1 {
		verb = "were"
	}
	return "Additional properties are not allowed (" + quotedList(sorted) + " " + verb + " unexpected)"
}

func quotedList(values []string) string {
	quoted := make([]string, len(values))
	for i, value := range values {
		quoted[i] = pythontext.Quote(value)
	}
	return strings.Join(quoted, ", ")
}

func minItems(limit int) schemaKeyword {
	return func(node schemaNode) *schemaFault {
		if node.value.kind != kindArray || len(node.value.items) >= limit {
			return nil
		}
		if limit == 1 {
			return node.fault(node.repr() + " should be non-empty")
		}
		return node.fault(node.repr() + " is too short")
	}
}

func items(schema jsonSchema) schemaKeyword {
	return func(node schemaNode) *schemaFault {
		if node.value.kind != kindArray {
			return nil
		}
		for i, item := range node.value.items {
			if fault := schema.check(node.child(strconv.Itoa(i), item)); fault != nil {
				return fault
			}
		}
		return nil
	}
}

func uniqueItems() schemaKeyword {
	return func(node schemaNode) *schemaFault {
		if node.value.kind != kindArray {
			return nil
		}
		seen := map[string]bool{}
		for _, item := range node.value.items {
			key := pythonRepr(item.raw)
			if seen[key] {
				return node.fault(node.repr() + " has non-unique elements")
			}
			seen[key] = true
		}
		return nil
	}
}

func minProperties(limit int) schemaKeyword {
	return func(node schemaNode) *schemaFault {
		if node.value.kind != kindObject || len(node.value.keys) >= limit {
			return nil
		}
		if limit == 1 {
			return node.fault(node.repr() + " should be non-empty")
		}
		return node.fault(node.repr() + " does not have enough properties")
	}
}

func maxProperties(limit int) schemaKeyword {
	return func(node schemaNode) *schemaFault {
		if node.value.kind != kindObject || len(node.value.keys) <= limit {
			return nil
		}
		return node.fault(node.repr() + " has too many properties")
	}
}

func oneOfRequired(alternatives ...string) schemaKeyword {
	return func(node schemaNode) *schemaFault {
		var matched []string
		for _, name := range alternatives {
			if _, present := node.value.fields[name]; node.value.kind != kindObject || present {
				matched = append(matched, name)
			}
		}
		switch len(matched) {
		case 0:
			return node.fault(node.repr() + " is not valid under any of the given schemas")
		case 1:
			return nil
		}
		reprs := make([]string, 0, len(matched))
		for _, name := range append(matched[1:], matched[0]) {
			reprs = append(reprs, "{'required': ["+pythontext.Quote(name)+"]}")
		}
		return node.fault(node.repr() + " is valid under each of " + strings.Join(reprs, ", "))
	}
}

func anyOfRequired(alternatives ...string) schemaKeyword {
	return func(node schemaNode) *schemaFault {
		if node.value.kind != kindObject {
			return nil
		}
		for _, name := range alternatives {
			if _, present := node.value.fields[name]; present {
				return nil
			}
		}
		return node.fault(node.repr() + " is not valid under any of the given schemas")
	}
}
