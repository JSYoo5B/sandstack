package image

import (
	_ "embed"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"
	"unicode/utf8"
)

var (
	//go:embed schemas/metadef_namespace.json
	metadefNamespaceSchemaDocument []byte

	metadefNamespaceSchema     = decodeSchema(metadefNamespaceSchemaDocument)
	metadefNamespaceListSchema = metadefListSchema("namespaces", metadefNamespaceSchema)
)

var metadefNamespaceFields = []string{
	"namespace", "display_name", "description", "visibility", "protected", "owner",
	"resource_type_associations", "properties", "objects", "tags",
}

func metadefListSchema(name string, item map[string]any) map[string]any {
	items := maps.Clone(item)
	delete(items, "definitions")
	return map[string]any{
		"name": name,
		"properties": map[string]any{
			name:     map[string]any{"type": "array", "items": items},
			"first":  schemaStringProperty,
			"next":   schemaStringProperty,
			"schema": schemaStringProperty,
		},
		"links": []map[string]string{
			{"rel": "first", "href": "{first}"},
			{"rel": "next", "href": "{next}"},
			{"rel": "describedby", "href": "{schema}"},
		},
		"definitions": item["definitions"],
	}
}

func validateMetadefNamespace(object map[string]any) error {
	properties := metadefNamespaceSchema["properties"].(map[string]any)
	var unknown []string
	for name := range object {
		if _, known := properties[name]; !known {
			unknown = append(unknown, pythonStringRepr(name))
		}
	}
	if len(unknown) != 0 {
		slices.Sort(unknown)
		verb := "was"
		if len(unknown) > 1 {
			verb = "were"
		}
		return metadefSchemaError("Additional properties are not allowed ("+strings.Join(unknown, ", ")+
			" "+verb+" unexpected)", "additionalProperties", "", metadefNamespaceSchema, object)
	}
	if _, present := object["namespace"]; !present {
		return metadefSchemaError("'namespace' is a required property", "required", "",
			metadefNamespaceSchema, object)
	}
	var constraint error
	for _, field := range metadefNamespaceFields {
		value, present := object[field]
		if !present {
			continue
		}
		schema := properties[field].(map[string]any)
		if reference, ok := schema["$ref"].(string); ok {
			definitions := metadefNamespaceSchema["definitions"].(map[string]any)
			schema = definitions[reference[strings.LastIndex(reference, "/")+1:]].(map[string]any)
		}
		kind := schema["type"].(string)
		if !metadefHasType(value, kind) {
			return metadefSchemaError(pythonValueRepr(value)+" is not of type '"+kind+"'", "type", field,
				schema, value)
		}
		text, isText := value.(string)
		if constraint != nil || !isText {
			continue
		}
		if limit, ok := schema["maxLength"].(float64); ok && utf8.RuneCountInString(text) > int(limit) {
			constraint = metadefSchemaError(pythonStringRepr(text)+" is too long", "maxLength", field, schema, value)
		}
		if choices, ok := schema["enum"].([]any); ok && !slices.Contains(choices, value) {
			constraint = metadefSchemaError(pythonStringRepr(text)+" is not one of "+pythonValueRepr(choices),
				"enum", field, schema, value)
		}
	}
	return constraint
}

func metadefHasType(value any, kind string) bool {
	switch value.(type) {
	case string:
		return kind == "string"
	case bool:
		return kind == "boolean"
	case []any:
		return kind == "array"
	case map[string]any:
		return kind == "object"
	}
	return false
}

func metadefSchemaError(message, validator, field string, schema, instance any) error {
	path, instancePath := "", ""
	if field != "" {
		path = "['properties']['" + field + "']"
		instancePath = "['" + field + "']"
	}
	indented := func(value any) string {
		return "    " + strings.ReplaceAll(pythonPretty(value, 0, 0, 0), "\n", "\n    ")
	}
	return errors.New("Provided object does not match schema 'namespace': " + message + "\n\n" +
		"Failed validating '" + validator + "' in schema" + path + ":\n" + indented(schema) + "\n\n" +
		"On instance" + instancePath + ":\n" + indented(instance))
}

func pythonValueRepr(value any) string {
	switch value := value.(type) {
	case nil:
		return "None"
	case bool:
		if value {
			return "True"
		}
		return "False"
	case string:
		return pythonStringRepr(value)
	case json.Number:
		return pythonNumberRepr(value)
	case float64:
		encoded, _ := json.Marshal(value)
		return string(encoded)
	case []any:
		items := make([]string, len(value))
		for i, item := range value {
			items[i] = pythonValueRepr(item)
		}
		return "[" + strings.Join(items, ", ") + "]"
	case map[string]any:
		members := make([]string, 0, len(value))
		for _, key := range slices.Sorted(maps.Keys(value)) {
			members = append(members, pythonStringRepr(key)+": "+pythonValueRepr(value[key]))
		}
		return "{" + strings.Join(members, ", ") + "}"
	}
	return ""
}

func pythonPretty(value any, indent, allowance, level int) string {
	whole := pythonValueRepr(value)
	if utf8.RuneCountInString(whole) <= pythonPrettyWidth-indent-allowance {
		return whole
	}
	switch value := value.(type) {
	case string:
		return pythonPrettyStringAt(value, indent, allowance, level == 0)
	case []any:
		items := make([]string, len(value))
		for i, item := range value {
			itemAllowance := 1
			if i == len(value)-1 {
				itemAllowance = allowance + 1
			}
			items[i] = pythonPretty(item, indent+1, itemAllowance, level+1)
		}
		return "[" + strings.Join(items, ",\n"+strings.Repeat(" ", indent+1)) + "]"
	case map[string]any:
		keys := slices.Sorted(maps.Keys(value))
		members := make([]string, len(keys))
		for i, key := range keys {
			name := pythonStringRepr(key)
			itemAllowance := 1
			if i == len(keys)-1 {
				itemAllowance = allowance + 1
			}
			column := indent + 1 + utf8.RuneCountInString(name) + 2
			members[i] = name + ": " + pythonPretty(value[key], column, itemAllowance, level+1)
		}
		return "{" + strings.Join(members, ",\n"+strings.Repeat(" ", indent+1)) + "}"
	}
	return whole
}
