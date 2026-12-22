package image

import (
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// validateImageProperty applies the image schema to a property outside the base
// attributes. Every name without a declared schema accepts only strings.
// https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/schema.py#L81-L147
func validateImageProperty(name string, value any) error {
	declared, known := imageSchemaProperty(name)
	path := "['properties'][" + pythonStringRepr(name) + "]"
	if !known {
		declared = orderedObject{{name: "type", value: "string"}}
		path = "['additionalProperties']"
	}
	refuse := func(message, validator string) error {
		return imageSchemaError(message, validator, path,
			"["+pythonStringRepr(name)+"]", declared, value)
	}
	kinds := []string{}
	declaredType, _ := declared.lookup("type")
	switch kind := declaredType.(type) {
	case string:
		kinds = append(kinds, kind)
	case []any:
		for _, item := range kind {
			kinds = append(kinds, item.(string))
		}
	}
	matches := func(kind string) bool {
		switch kind {
		case "null":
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
	if limit, ok := schemaLimit(declared); ok && utf8.RuneCountInString(text) > limit {
		return refuse(pythonStringRepr(text)+" is too long", "maxLength")
	}
	declaredPattern, _ := declared.lookup("pattern")
	if pattern, ok := declaredPattern.(string); ok && !regexp.MustCompile(pattern).MatchString(text) {
		return refuse(pythonStringRepr(text)+" does not match "+pythonStringRepr(pattern), "pattern")
	}
	declaredChoices, _ := declared.lookup("enum")
	if choices, ok := declaredChoices.([]any); ok && !slices.Contains(choices, any(text)) {
		return refuse(pythonStringRepr(text)+" is not one of "+pythonValueRepr(choices), "enum")
	}
	return nil
}

// validateImageTags returns the tags of a whole-list replacement.
func validateImageTags(value any) ([]string, error) {
	tags, err := imageTagList(value)
	if err == nil && len(tags) > maxImageTags {
		return nil, errImageTagLimit
	}
	return tags, err
}

// imageTagList applies the image schema to a tag list.
func imageTagList(value any) ([]string, error) {
	declared, _ := imageSchemaProperty("tags")
	entries, ok := value.([]any)
	if !ok {
		return nil, imageSchemaError(pythonValueRepr(value)+" is not of type 'array'", "type",
			"['properties']['tags']", "['tags']", declared, value)
	}
	tags := make([]string, len(entries))
	for i, entry := range entries {
		items, _ := declared.lookup("items")
		refuse := func(message, validator string) error {
			return imageSchemaError(message, validator, "['properties']['tags']['items']",
				"['tags']["+strconv.Itoa(i)+"]", items, entry)
		}
		text, ok := entry.(string)
		if !ok {
			return nil, refuse(pythonValueRepr(entry)+" is not of type 'string'", "type")
		}
		if utf8.RuneCountInString(text) > maxImageTextLength {
			return nil, refuse(pythonStringRepr(text)+" is too long", "maxLength")
		}
		tags[i] = text
	}
	return tags, nil
}

var orderedImageSchema, _ = decodeImageValue(imageSchemaDocument)

func imageSchemaProperty(name string) (orderedObject, bool) {
	properties, _ := orderedImageSchema.(orderedObject).lookup("properties")
	declared, found := properties.(orderedObject).lookup(name)
	object, ok := declared.(orderedObject)
	return object, found && ok
}

func schemaLimit(declared orderedObject) (int, bool) {
	value, _ := declared.lookup("maxLength")
	number, ok := value.(json.Number)
	if !ok {
		return 0, false
	}
	limit, err := strconv.Atoi(number.String())
	return limit, err == nil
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
