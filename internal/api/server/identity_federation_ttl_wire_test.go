package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
)

// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/federation/schema.py
func TestIdentityProviderAuthorizationTTLWithDecimalPointWire(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "")
	headers := map[string]string{"X-Auth-Token": admin.ID}
	path := "/identity/v3/OS-FEDERATION/identity_providers/decimal"

	for _, test := range []struct {
		method, body, ttl string
		status            int
	}{
		{http.MethodPut, `{"identity_provider":{"authorization_ttl":2.0}}`, `2`, http.StatusCreated},
		{http.MethodPatch, `{"identity_provider":{"authorization_ttl":3e1}}`, `30`, http.StatusOK},
	} {
		status, _, data := request(t, instance, test.method, path, test.body, headers)

		assert.Equal(t, test.status, status, "%s", data)
		assert.Contains(t, string(data), `"authorization_ttl":`+test.ttl, test.body)
	}
}
