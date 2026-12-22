package compute

import (
	"net/url"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNovaIPQueryValidatesRegexSyntaxAndKeepsSubstringOperandRaw(t *testing.T) {
	for _, value := range []string{"10.20.0.3", "10.20", "%", "_", ".*", "^10.20.0.3$", " \u00a0%\u2003 "} {
		options, fault := parseServerListQuery(url.Values{"ip": {value}}.Encode())
		require.Empty(t, fault)
		require.NotNil(t, options.ip)
		assert.Equal(t, value, *options.ip)
		assert.Equal(t, value, options.query.Get("ip"))
	}
	for _, tc := range []struct{ value, want string }{
		{"", "Invalid input for query parameters ip. Value: . '' is not a 'regex'"},
		{"[", "Invalid input for query parameters ip. Value: [. '[' is not a 'regex'"},
		{`10\.20`, "The IP filter does not support backslash escaping."},
	} {
		_, fault := parseServerListQuery(url.Values{"ip": {tc.value}}.Encode())
		assert.Equal(t, tc.want, fault)
	}
	repeated, fault := parseServerListQuery("ip=a&ip=b")
	require.Empty(t, fault)
	require.NotNil(t, repeated.ip)
	assert.Equal(t, "b", *repeated.ip)
	options, fault := parseServerListQuery("")
	require.Empty(t, fault)
	assert.Nil(t, options.ip)
}
