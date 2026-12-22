package image

import (
	_ "embed"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

var (
	//go:embed schemas/metadef_namespace.json
	metadefNamespaceSchemaDocument []byte
	//go:embed schemas/metadef_resource_type.json
	metadefAssociationSchemaDocument []byte

	metadefNamespaceSchema     = decodeSchema(metadefNamespaceSchemaDocument)
	metadefNamespaceListSchema = metadefListSchema("namespaces", metadefNamespaceSchema)

	metadefAssociationSchema     = decodeSchema(metadefAssociationSchemaDocument)
	metadefAssociationListSchema = metadefListSchema("resource_type_associations", metadefAssociationSchema)
)

var (
	metadefNamespaceFields = []string{
		"namespace", "display_name", "description", "visibility", "protected", "owner",
		"resource_type_associations", "properties", "objects", "tags",
	}
	metadefAssociationFields = []string{"name", "prefix", "properties_target"}
)

func metadefListSchema(name string, item map[string]any) map[string]any {
	items := maps.Clone(item)
	delete(items, "definitions")
	list := map[string]any{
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
	}
	if definitions, ok := item["definitions"]; ok {
		list["definitions"] = definitions
	}
	return list
}

func validateMetadefNamespace(object map[string]any) error {
	if err := validateMetadef(metadefNamespaceSchema, metadefNamespaceFields, object); err != nil {
		return err
	}
	associations, _ := object["resource_type_associations"].([]any)
	if len(associations) == 0 {
		return nil
	}
	name := metadefNamespaceSchema["name"].(string)
	properties := metadefNamespaceSchema["properties"].(map[string]any)
	item := properties["resource_type_associations"].(map[string]any)["items"].(map[string]any)
	path := "['properties']['resource_type_associations']['items']"
	instancePath := func(index int) string {
		return "['resource_type_associations'][" + strconv.Itoa(index) + "]"
	}
	for index, association := range associations {
		if !metadefHasType(association, "object") {
			return metadefSchemaError(name, pythonValueRepr(association)+" is not of type 'object'", "type",
				path, instancePath(index), item, association)
		}
	}
	for index, association := range associations {
		for _, field := range metadefAssociationFields {
			value, present := association.(map[string]any)[field]
			if !present || metadefHasType(value, "string") {
				continue
			}
			schema := item["properties"].(map[string]any)[field]
			return metadefSchemaError(name, pythonValueRepr(value)+" is not of type 'string'", "type",
				path+"['properties']['"+field+"']", instancePath(index)+"['"+field+"']", schema, value)
		}
	}
	return nil
}

func validateMetadef(document map[string]any, fields []string, object map[string]any) error {
	name := document["name"].(string)
	properties := document["properties"].(map[string]any)
	var unknown []string
	for member := range object {
		if _, known := properties[member]; !known {
			unknown = append(unknown, pythonStringRepr(member))
		}
	}
	if len(unknown) != 0 {
		slices.Sort(unknown)
		verb := "was"
		if len(unknown) > 1 {
			verb = "were"
		}
		return metadefSchemaError(name, "Additional properties are not allowed ("+strings.Join(unknown, ", ")+
			" "+verb+" unexpected)", "additionalProperties", "", "", document, object)
	}
	for _, required := range document["required"].([]any) {
		if _, present := object[required.(string)]; !present {
			return metadefSchemaError(name, pythonValueRepr(required)+" is a required property", "required",
				"", "", document, object)
		}
	}
	var constraint error
	for _, field := range fields {
		value, present := object[field]
		if !present {
			continue
		}
		schema := properties[field].(map[string]any)
		if reference, ok := schema["$ref"].(string); ok {
			definitions := document["definitions"].(map[string]any)
			schema = definitions[reference[strings.LastIndex(reference, "/")+1:]].(map[string]any)
		}
		path, instancePath := "['properties']['"+field+"']", "['"+field+"']"
		refuse := func(message, validator string) error {
			return metadefSchemaError(name, message, validator, path, instancePath, schema, value)
		}
		kind := schema["type"].(string)
		if !metadefHasType(value, kind) {
			return refuse(pythonValueRepr(value)+" is not of type '"+kind+"'", "type")
		}
		text, isText := value.(string)
		if constraint != nil || !isText {
			continue
		}
		if limit, ok := schema["maxLength"].(float64); ok && utf8.RuneCountInString(text) > int(limit) {
			constraint = refuse(pythonStringRepr(text)+" is too long", "maxLength")
		}
		if choices, ok := schema["enum"].([]any); ok && !slices.Contains(choices, value) {
			constraint = refuse(pythonStringRepr(text)+" is not one of "+pythonValueRepr(choices), "enum")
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

func metadefSchemaError(
	name, message, validator, path, instancePath string, schema, instance any,
) error {
	indented := func(value any) string {
		return "    " + strings.ReplaceAll(pythonPretty(value, 0, 0, 0), "\n", "\n    ")
	}
	return errors.New("Provided object does not match schema '" + name + "': " + message + "\n\n" +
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
