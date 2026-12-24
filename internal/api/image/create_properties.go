package image

import (
	"bytes"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"unicode/utf8"
)

const reservedNamespace = "os_glance"

var (
	disallowedCreateAttributes = []string{"direct_url", "self", "file", "schema", "stores"}
	readOnlyCreateAttributes   = []string{"created_at", "updated_at", "status", "checksum", "size", "virtual_size"}
	reservedProperties         = []string{"location", "deleted", "deleted_at"}
)

type reservedPropertyError struct{ name string }

func (e *reservedPropertyError) Error() string { return "Attribute '" + e.name + "' is reserved." }

func checkDisallowedAttributes(fields map[string]json.RawMessage) error {
	for _, name := range disallowedCreateAttributes {
		if _, found := fields[name]; found {
			return &imagePatchPermissionError{name: name, reason: "read-only"}
		}
	}
	return nil
}

// objectKeys returns the member names of a valid JSON object in request order.
func objectKeys(data []byte) []string {
	decoder := json.NewDecoder(bytes.NewReader(data))
	var keys []string
	seen := make(map[string]bool)
	if _, err := decoder.Token(); err != nil {
		return nil
	}
	for decoder.More() {
		token, err := decoder.Token()
		var value json.RawMessage
		if err != nil || decoder.Decode(&value) != nil {
			return keys
		}
		if key, ok := token.(string); ok && !seen[key] {
			seen[key] = true
			keys = append(keys, key)
		}
	}
	return keys
}

// parseCreateProperties applies the schema to every custom property before the
// name checks, in the order Glance refuses them.
// https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/api/v2/images.py#L1546-L1590
func parseCreateProperties(names []string, fields map[string]json.RawMessage) (map[string]string, error) {
	properties := map[string]string{}
	for _, name := range names {
		value, err := decodeImageValue(fields[name])
		if err != nil {
			return nil, errImageCreate
		}
		if err := validateImageProperty(name, value); err != nil {
			return nil, err
		}
		text, _ := value.(string)
		properties[name] = text
	}
	for _, name := range names {
		if utf8.RuneCountInString(name) > maxImageTextLength {
			return nil, errors.New("Custom property should not be greater than 255 characters.")
		}
		if slices.Contains(reservedProperties, name) || strings.HasPrefix(name, reservedNamespace) {
			return nil, &reservedPropertyError{name: name}
		}
	}
	return properties, nil
}
