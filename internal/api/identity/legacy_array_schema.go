package identity

import (
	"strconv"
	"strings"

	appidentity "github.com/JSYoo5B/sandstack/internal/app/identity"
)

// legacyLocation carries jsonschema's schema and instance paths separately.
// Array indices belong only to the instance path; items belongs to the schema.
type legacyLocation struct {
	schema   []string
	instance []any
}

func (l legacyLocation) property(name string) legacyLocation {
	return legacyLocation{
		schema:   append(append([]string{}, l.schema...), "properties", name),
		instance: append(append([]any{}, l.instance...), name),
	}
}

func (l legacyLocation) item(index int) legacyLocation {
	return legacyLocation{
		schema:   append(append([]string{}, l.schema...), "items"),
		instance: append(append([]any{}, l.instance...), index),
	}
}

func (l legacyLocation) failure(message, keyword string, definition pyDict, instance any) error {
	schemaPath, instancePath := "schema", "instance"
	for _, part := range l.schema {
		schemaPath += "[" + pythonRepr(part) + "]"
	}
	var field []string
	for _, part := range l.instance {
		switch value := part.(type) {
		case int:
			index := strconv.Itoa(value)
			instancePath += "[" + index + "]"
			field = append(field, index)
		case string:
			instancePath += "[" + pythonRepr(value) + "]"
			field = append(field, value)
		}
	}
	if len(field) != 0 {
		message = "Invalid input for field '" + strings.Join(field, "/") + "': " + message
	}
	return appidentity.ValidationError{Message: message + "\n\nFailed validating " + pythonRepr(keyword) +
		" in " + schemaPath + ":\n    " + pformatIndented(definition) + "\n\nOn " + instancePath + ":\n    " +
		pformatIndented(pyValue(instance))}
}

func legacyValidateArray(definition pyDict, instance any) error {
	location := legacyLocation{}
	for _, keyword := range definition {
		if keyword.key == "items" {
			if items, ok := instance.([]any); ok {
				for index, item := range items {
					if err := legacyObjectAt(keyword.value.(pyDict), item, location.item(index)); err != nil {
						return err
					}
				}
			}
			continue
		}
		if message, failed := legacyKeyword(definition, keyword, pyValue(instance)); failed {
			return location.failure(message, keyword.key, definition, instance)
		}
	}
	return nil
}
