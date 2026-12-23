package identity

import (
	"encoding/json"
	"net/url"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRegisteredLimitNumericAndUnicodeSchemaContracts(t *testing.T) {
	for _, value := range []string{"-1", "0", "1.0", "2147483647"} {
		message, valid := registeredLimitInteger.validate(json.Number(value))
		assert.True(t, valid, message)
	}
	for _, value := range []any{json.Number("-2"), json.Number("2147483648"), json.Number("1.5"), true, "1", nil} {
		_, valid := registeredLimitInteger.validate(value)
		assert.False(t, valid, "%v", value)
	}
	for _, value := range []string{" \t\n", "\u00a0\u2003", "\x1c\x1f"} {
		message, valid := registeredLimitName.validate(value)
		assert.False(t, valid, value)
		assert.Contains(t, message, "does not match")
	}
	for _, value := range []string{" resource ", "\ufeff", "한도"} {
		message, valid := registeredLimitName.validate(value)
		assert.True(t, valid, message)
	}
}

func TestRegisteredLimitRequestLimitKeepsFirstAndCapsPythonIntegers(t *testing.T) {
	for _, tc := range []struct {
		input string
		want  int
	}{
		{"0", 0}, {"-0", 0}, {" +１_０ ", 10}, {"1001", 1000}, {"999999999999999999999999", 1000}, {"bad", -2}, {"-1", -1}, {"-2", -2},
	} {
		limit := registeredLimitRequestLimit(url.Values{"limit": {tc.input, "2"}})
		require.NotNil(t, limit)
		assert.Equal(t, tc.want, *limit, tc.input)
	}
	assert.Nil(t, registeredLimitRequestLimit(nil))
	assert.Nil(t, registeredLimitRequestLimit(url.Values{"limit": {""}}))
}
