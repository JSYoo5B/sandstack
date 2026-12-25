package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/server/flask/common.py#L838-L854
func TestKeystoneAppliesFiltersInRequestOrderWire(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	user := createGrantUser(t, instance, admin, "filter-order", "default")
	group := createGrantResource(t, instance, admin, "group", `{"group":{"name":"filter-order"}}`)
	for path, body := range map[string]string{
		"/groups/" + group + "/users/" + user:                                          "",
		"/projects/" + bootstrapProjectID + "/users/" + user + "/roles/" + adminRoleID: "",
		"/OS-FEDERATION/identity_providers/order":                                      `{"identity_provider":{"enabled":true}}`,
		"/OS-FEDERATION/service_providers/order": `{"service_provider":{"enabled":true,` +
			`"auth_url":"https://sp.example.test/auth","sp_url":"https://sp.example.test/sp"}}`,
	} {
		status, data := keystoneRequest(t, instance, admin, http.MethodPut, path, body)
		require.Less(t, status, http.StatusBadRequest, "%s", data)
	}

	for _, list := range []struct{ path, text, collection string }{
		{"/groups/" + group + "/users", "name", "users"},
		{"/projects", "name", "projects"},
		{"/users/" + user + "/projects", "name", "projects"},
		{"/domains", "name", "domains"},
		{"/OS-FEDERATION/identity_providers", "id", "identity_providers"},
		{"/OS-FEDERATION/service_providers", "id", "service_providers"},
	} {
		none, enabled := list.text+"__contains=no-such-text", "enabled__contains=True"

		status, data := keystoneRequest(t, instance, admin, http.MethodGet, list.path+"?"+none+"&"+enabled, "")
		if assert.Equal(t, http.StatusOK, status, "%s: %s", list.path, data) {
			assert.Empty(t, listedIDs(t, data, list.collection), list.path)
		}

		status, data = keystoneRequest(t, instance, admin, http.MethodGet, list.path+"?"+enabled+"&"+none, "")
		assert.Equal(t, http.StatusBadRequest, status, "%s: %s", list.path, data)
	}
}

// https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/common/sql/core.py#L420-L519
func TestDomainNameComparatorsWire(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID

	for query, want := range map[string][]string{
		"name__icontains=d_fault":  {"default"},
		"name__icontains=d%25t":    {"default"},
		"name__contains=d_fault":   {},
		"name__contains=efault":    {"default"},
		"name__equals=no-such-one": {},
		"name__unknown=none":       {"default"},
	} {
		status, data := keystoneRequest(t, instance, admin, http.MethodGet, "/domains?"+query, "")

		require.Equal(t, http.StatusOK, status, "%s", data)
		assert.Equal(t, want, listedIDs(t, data, "domains"), query)
	}
}
