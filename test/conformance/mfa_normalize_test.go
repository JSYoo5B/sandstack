package conformance

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNormalizationPreservesRequestedMethodOrderAndReceiptPresence(t *testing.T) {
	normalizer := NewNormalizer()
	normalizer.Endpoint("identity", "https://identity.example/identity/")
	raw := rawExchange(http.MethodPost, "https://identity.example/identity/v3/auth/tokens", http.StatusUnauthorized,
		`{"receipt":{"methods":["token","password"]},"required_auth_methods":[["token","password"],["password","oauth1"]]}`)
	raw.RequestBody = []byte(`{"auth":{"identity":{"methods":["token","password"]}}}`)
	raw.RequestHeader.Set("Openstack-Auth-Receipt", "private-input-receipt")
	raw.ResponseHeader.Set("Openstack-Auth-Receipt", "private-output-receipt")

	transcript := normalizer.Transcript("mfa", "test", []Raw{raw})

	require.Len(t, transcript.Exchanges, 1)
	exchange := transcript.Exchanges[0]
	assert.Equal(t, "{receipt}", exchange.RequestHeaders["Openstack-Auth-Receipt"])
	assert.Equal(t, "{receipt}", exchange.ResponseHeaders["Openstack-Auth-Receipt"])
	request := exchange.RequestBody.(map[string]any)["auth"].(map[string]any)["identity"].(map[string]any)
	assert.Equal(t, []any{"token", "password"}, request["methods"])
	body := exchange.ResponseBody.(map[string]any)
	assert.Equal(t, []any{"password", "token"}, body["receipt"].(map[string]any)["methods"])
	assert.Equal(t, []any{[]any{"oauth1", "password"}, []any{"password", "token"}}, body["required_auth_methods"])

	raw.RequestHeader.Del("Openstack-Auth-Receipt")
	raw.ResponseHeader.Del("Openstack-Auth-Receipt")
	absent := normalizer.Transcript("mfa", "test", []Raw{raw})
	assert.NotContains(t, absent.Exchanges[0].RequestHeaders, "Openstack-Auth-Receipt")
	assert.NotContains(t, absent.Exchanges[0].ResponseHeaders, "Openstack-Auth-Receipt")
}
