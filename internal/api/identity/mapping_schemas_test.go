package identity

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Expected messages were checked against jsonschema 4.26.0 Draft4Validator
// using the three schemas in Keystone f6ee80e1 federation/utils.py44–225.
func TestMappingSchemasValidateAllVersions(t *testing.T) {
	for _, version := range []string{"1.0", "2.0", "3.0"} {
		t.Run(version, func(t *testing.T) {
			for _, input := range []string{
				`{"rules":[{"local":[],"remote":[{"type":"REMOTE_USER"}]}]}`,
				`{"rules":[{"local":[{"user":{"name":"","email":"not-an-email","type":"local","domain":{}},"group":{"name":"g","domain":{"id":"d","name":"domain"}},"groups":"{0}","group_ids":"{1}","domain":{}}],"remote":[{"type":"x","any_one_of":[null,{},1],"regex":true},{"type":"x","not_any_of":[]},{"type":"x","blacklist":[]},{"type":"x","whitelist":[]}]}],"extra":"allowed"}`,
			} {
				body, err := decodeOrdered([]byte(input))
				require.NoError(t, err)
				assert.NoError(t, validateMappingSchema(version, body.(*object)), input)
			}
			for _, test := range []struct{ input, want string }{
				{`{}`, "'rules' is a required property\n"},
				{`{"rules":[]}`, "[] should be non-empty\n"},
				{`{"rules":[{}]}`, "'local' is a required property\n'remote' is a required property\n"},
				{`{"rules":[{"local":[],"remote":[{},null]}]}`, "None is not of type 'object'\nNone is not valid under any of the given schemas\n{} is not valid under any of the given schemas\n"},
				{`{"rules":[{"local":[{"group":{"id":"g","name":"g","domain":{}}}],"remote":[{"type":"x","any_one_of":[],"whitelist":[]}]}]}`, "{'id': 'g', 'name': 'g', 'domain': {}} is not valid under any of the given schemas\n{'type': 'x', 'any_one_of': [], 'whitelist': []} is not valid under any of the given schemas\n"},
			} {
				body, err := decodeOrdered([]byte(test.input))
				require.NoError(t, err)
				err = validateMappingSchema(version, body.(*object))
				require.Error(t, err)
				assert.Equal(t, test.want, err.Error())
			}
		})
	}
}

func TestMappingSchemaVersionSpecificProperties(t *testing.T) {
	for _, test := range []struct{ version, input, want string }{
		{"1.0", `{"rules":[{"local":[{"projects":[{"name":"p","roles":[{"name":"r"}],"domain":{}}]}],"remote":[{"type":"x"}]}]}`, "Additional properties are not allowed ('domain' was unexpected)\n"},
		{"2.0", `{"rules":[{"local":[{"projects":[{"name":"p","roles":[{"name":"r"}],"domain":{}}]}],"remote":[{"type":"x"}]}]}`, ""},
		{"2.0", `{"rules":[{"local":[{"projects_json":"not-json"}],"remote":[{"type":"x"}]}]}`, "Additional properties are not allowed ('projects_json' was unexpected)\n"},
		{"3.0", `{"rules":[{"local":[{"projects_json":"not-json"}],"remote":[{"type":"x"}]}]}`, ""},
	} {
		body, err := decodeOrdered([]byte(test.input))
		require.NoError(t, err)
		err = validateMappingSchema(test.version, body.(*object))
		if test.want == "" {
			assert.NoError(t, err)
		} else {
			require.Error(t, err)
			assert.Equal(t, test.want, err.Error())
		}
	}
}

func TestSchemaOneOfReportsOnlyParentFailure(t *testing.T) {
	first := schema{types: []string{"string"}, definition: pyDict{{"type", "string"}}}
	second := schema{minLength: 1, definition: pyDict{{"minLength", int64(1)}}}
	validator := schema{oneOf: []schema{first, second}}
	var failures []schemaError
	validator.check("x", nil, &failures)
	require.Len(t, failures, 1)
	assert.Equal(t, "'x' is valid under each of {'minLength': 1}, {'type': 'string'}", failures[0].message)
	var none []schemaError
	schema{oneOf: []schema{first, {types: []string{"array"}}}}.check(nil, nil, &none)
	require.Len(t, none, 1)
	assert.Equal(t, "None is not valid under any of the given schemas", none[0].message)
}

func TestMappingValidationEscapesPythonNonprintingCharacters(t *testing.T) {
	body, err := decodeOrdered([]byte(`{"rules":"\u00a0\u0085\u200b\u2028\udb40\udc01"}`))
	require.NoError(t, err)

	err = validateMappingSchema("1.0", body.(*object))

	require.Error(t, err)
	assert.Equal(t, "'\\xa0\\x85\\u200b\\u2028\\U000e0001' is not of type 'array'\n", err.Error())
}

func TestMappingSchemaRendersOverflowingDecimalAsPythonFloat(t *testing.T) {
	body, err := decodeOrdered([]byte(`{"schema_version":"1.0","rules":[{"local":[{"groups":1e400}],"remote":[{"type":"user"}]}]}`))
	require.NoError(t, err)

	err = validateMappingSchema("1.0", body.(*object))

	require.Error(t, err)
	assert.EqualError(t, err, "inf is not of type 'string'\n")
}
