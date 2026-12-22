package image

import (
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strings"
)

// validateImageProperty applies the image schema to a property outside the base
// attributes. Every name without a declared schema accepts only strings.
// https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/schema.py#L81-L147
func validateImageProperty(name string, value any) error {
	declared, known := imageSchema["properties"].(map[string]any)[name].(map[string]any)
	path := "['properties'][" + pythonStringRepr(name) + "]"
	if !known {
		declared = schemaStringProperty
		path = "['additionalProperties']"
	}
	refuse := func(message, validator string) error {
		return imageSchemaError(message, validator, path,
			"["+pythonStringRepr(name)+"]", declared, value)
	}
	kinds := []string{}
	switch kind := declared["type"].(type) {
	case string:
		kinds = append(kinds, kind)
	case []any:
		for _, item := range kind {
			kinds = append(kinds, item.(string))
		}
	}
	matches := func(kind string) bool {
		if kind == "null" {
			return value == nil
		}
		return metadefHasType(value, kind)
	}
	if !slices.ContainsFunc(kinds, matches) {
		return refuse(pythonValueRepr(value)+" is not of type '"+strings.Join(kinds, "', '")+"'", "type")
	}
	text, ok := value.(string)
	if !ok {
		return nil
	}
	if pattern, ok := declared["pattern"].(string); ok && !regexp.MustCompile(pattern).MatchString(text) {
		return refuse(pythonStringRepr(text)+" does not match "+pythonStringRepr(pattern), "pattern")
	}
	if choices, ok := declared["enum"].([]any); ok && !slices.Contains(choices, any(text)) {
		return refuse(pythonStringRepr(text)+" is not one of "+pythonValueRepr(choices), "enum")
	}
	return nil
}

func decodeImageValue(raw json.RawMessage) (any, error) {
	decoder := json.NewDecoder(strings.NewReader(string(raw)))
	decoder.UseNumber()
	var value any
	err := decoder.Decode(&value)
	return value, err
}

// imageSchemaError formats a jsonschema refusal of an image attribute.
func imageSchemaError(message, validator, path, instancePath string, schema, instance any) error {
	indented := func(value any) string {
		return "    " + strings.ReplaceAll(pythonPretty(value, 0, 0, 0), "\n", "\n    ")
	}
	return errors.New("Provided object does not match schema 'image': " + message + "\n\n" +
		"Failed validating '" + validator + "' in schema" + path + ":\n" + indented(schema) + "\n\n" +
		"On instance" + instancePath + ":\n" + indented(instance))
}
