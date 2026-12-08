package identity

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestIdentityProviderTTLHasNoSchemaMaximumAndChecksLargeNegativeIntegers(t *testing.T) {
	large := strings.Repeat("9", 400)
	for _, value := range []string{large, "0", "1.0", "null"} {
		body, err := decodeOrdered([]byte(`{"identity_provider":{"authorization_ttl":` + value + `}}`))
		require.NoError(t, err)
		message, valid := identityProviderCreateSchema.validate(body)
		assert.True(t, valid, message)
	}
	body, err := decodeOrdered([]byte(`{"identity_provider":{"authorization_ttl":-` + large + `}}`))
	require.NoError(t, err)
	message, valid := identityProviderCreateSchema.validate(body)
	assert.False(t, valid)
	assert.Contains(t, message, "is less than the minimum of 0")
	assert.NotContains(t, message, "is not of type")
	message, valid = registeredLimitInteger.validate(json.Number(large))
	assert.False(t, valid)
	assert.Contains(t, message, "is greater than the maximum of 2147483647")
}

func TestIdentityProviderSchemasKeepDeclaredNullableAndBooleanShapes(t *testing.T) {
	for _, input := range []string{
		`{}`,
		`{"identity_provider":{"remote_ids":null,"authorization_ttl":null,"domain_id":null}}`,
		`{"identity_provider":{"enabled":"False","description":""}}`,
		`{"identity_provider":{"remote_ids":["", "` + strings.Repeat("界", 255) + `"]}}`,
	} {
		body, err := decodeOrdered([]byte(input))
		require.NoError(t, err)
		message, valid := identityProviderCreateSchema.validate(body)
		assert.True(t, valid, message)
	}
	for _, input := range []string{
		`{"identity_provider":{"enabled":null}}`,
		`{"identity_provider":{"authorization_ttl":true}}`,
		`{"identity_provider":{"authorization_ttl":1.5}}`,
		`{"identity_provider":{"remote_ids":["same","same"]}}`,
	} {
		body, err := decodeOrdered([]byte(input))
		require.NoError(t, err)
		_, valid := identityProviderCreateSchema.validate(body)
		assert.False(t, valid, input)
	}
}

func TestIdentityProviderCreateValidationReportsCommonPropertiesBeforeDomain(t *testing.T) {
	body, err := decodeOrdered([]byte(`{"identity_provider":{"enabled":3,"domain_id":3}}`))
	require.NoError(t, err)
	message, valid := identityProviderCreateSchema.validate(body)
	assert.False(t, valid)
	assert.Contains(t, message, "field/attribute enabled.")
	assert.NotContains(t, message, "field/attribute domain_id.")
}
