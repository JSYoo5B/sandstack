package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/pecan_wsgi/hooks/policy_enforcement.py#L111-L139
func TestNeutronCollectionMethodsWire(t *testing.T) {
	wire := newNeutronWire(t)
	routersPath := networkPath + "/v2.0/routers"
	network := wire.createNetwork("collection-methods")["id"].(string)

	for _, test := range []struct{ path, kind, message string }{
		{networksPath, "NetworkNotFound", "Network None could not be found."},
		{routersPath, "RouterNotFound", "Router None could not be found"},
		{securityGroupsPath, "SecurityGroupNotFound", "Security group None does not exist"},
	} {
		for _, method := range []string{http.MethodPut, http.MethodDelete} {
			status, body := wire.call(method, test.path+"?bogus=1", "")

			assert.Equal(t, http.StatusNotFound, status, "%s %s", method, test.path)
			assert.JSONEq(t, neutronError(test.kind, test.message), string(body), "%s %s", method, test.path)
		}
	}
	status, body := wire.call(http.MethodPut, networksPath, `[]`)
	assert.Equal(t, http.StatusBadRequest, status)
	assert.JSONEq(t, neutronError("HTTPBadRequest", "Body contains invalid data"), string(body))
	for _, path := range []string{networksPath, routersPath} {
		status, body = wire.call(http.MethodPut, path, `{`)
		assert.Equal(t, http.StatusBadRequest, status, path)
		assert.JSONEq(t, neutronError("HTTPBadRequest", "Body contains invalid data"), string(body), path)
	}
	status, body = wire.call(http.MethodDelete, routersPath, `{`)
	assert.Equal(t, http.StatusNotFound, status)
	assert.JSONEq(t, neutronError("RouterNotFound", "Router None could not be found"), string(body))
	status, _, _ = request(t, startServer(t, ""), http.MethodPut, routersPath, `{`, nil)
	assert.Equal(t, http.StatusUnauthorized, status)
	status, body = wire.call(http.MethodPut, networksPath, `{"networks":[]}`)
	assert.Equal(t, http.StatusBadRequest, status)
	assert.JSONEq(t, neutronError("HTTPBadRequest", "Bulk operation not supported"), string(body))

	status, listed := wire.call(http.MethodGet, networksPath, "")
	require.Equal(t, http.StatusOK, status)
	status, body = wire.call(http.MethodOptions, networksPath+"?bogus=1&name=absent", "")
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.JSONEq(t, string(listed), string(body))

	status, body = wire.call(http.MethodOptions, networksPath+"?fields=id", "")
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.Contains(t, string(body), `{"id":"`+network+`"}`)

	status, body = wire.call(http.MethodOptions, routersPath, "")
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.JSONEq(t, `{"routers":[]}`, string(body))

	status, _ = wire.call(http.MethodPatch, routersPath, "")
	assert.Equal(t, http.StatusMethodNotAllowed, status)
}
