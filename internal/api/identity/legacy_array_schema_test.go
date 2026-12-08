package identity

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLegacyArrayValidationKeepsStructuredErrorPaths(t *testing.T) {
	definition := pyDict{{"type", "array"}, {"items", pyDict{
		{"type", "object"},
		{"properties", pyDict{{"id", pyDict{{"type", "string"}}}}},
		{"minProperties", int64(1)}, {"maxProperties", int64(1)},
		{"additionalProperties", false},
	}}}
	item := func(keys []string, values map[string]any) *object {
		return &object{keys: keys, values: values}
	}

	err := legacyValidateArray(definition, []any{item([]string{"id"}, map[string]any{"id": int64(7)})})

	require.Error(t, err)
	assert.Equal(t, "Invalid input for field '0/id': 7 is not of type 'string'\n\n"+
		"Failed validating 'type' in schema['items']['properties']['id']:\n"+
		"    {'type': 'string'}\n\nOn instance[0]['id']:\n    7", err.Error())

	for name, test := range map[string]struct {
		value any
		want  string
	}{
		"wrong root type": {nil, "None is not of type 'array'"},
		"wrong item type": {[]any{"id"}, "Invalid input for field '0': 'id' is not of type 'object'"},
		"empty item":      {[]any{item(nil, nil)}, "Invalid input for field '0': {} should be non-empty"},
		"extra property": {[]any{item([]string{"other"}, map[string]any{"other": "x"})},
			"Invalid input for field '0': Additional properties are not allowed ('other' was unexpected)"},
		"too many properties": {[]any{item([]string{"id", "other"}, map[string]any{"id": "x", "other": "y"})},
			"Invalid input for field '0': {'id': 'x', 'other': 'y'} has too many properties"},
	} {
		t.Run(name, func(t *testing.T) {
			err := legacyValidateArray(definition, test.value)

			require.Error(t, err)
			assert.Contains(t, err.Error(), test.want+"\n\nFailed validating")
		})
	}
	assert.NoError(t, legacyValidateArray(definition, []any{}))
	assert.NoError(t, legacyValidateArray(definition, []any{item([]string{"id"}, map[string]any{"id": "role"})}))
}

func TestLegacyPatternUsesPythonUnicodeWhitespace(t *testing.T) {
	definition := pyDict{{"type", "string"}, {"pattern", `[\S]+`}}

	assert.Error(t, legacyValidate(definition, "\u00a0\u001c"))
	assert.NoError(t, legacyValidate(definition, " role "))
}

func TestLegacyObjectValidationRetainsRootPropertyPaths(t *testing.T) {
	definition := pyDict{{"type", "object"}, {"properties", pyDict{{"id", pyDict{{"type", "string"}}}}}}
	instance := &object{keys: []string{"id"}, values: map[string]any{"id": nil}}

	err := legacyValidateObject(definition, instance)

	require.Error(t, err)
	assert.Equal(t, "Invalid input for field 'id': None is not of type 'string'\n\n"+
		"Failed validating 'type' in schema['properties']['id']:\n    {'type': 'string'}\n\n"+
		"On instance['id']:\n    None", err.Error())
}

func TestLegacyIDPatternKeepsPythonFinalNewlineAnchor(t *testing.T) {
	definition := pyDict{{"type", "string"}, {"pattern", `^[a-zA-Z0-9-]+$`}}

	assert.NoError(t, legacyValidate(definition, "role\n"))
	for _, value := range []string{"\n", "role\n\n", "role\r\n", "role\nmore"} {
		assert.Error(t, legacyValidate(definition, value), value)
	}
}
