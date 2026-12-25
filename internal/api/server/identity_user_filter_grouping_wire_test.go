package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Werkzeug yields every value of a repeated key at the key's first position, so
// the second name filter empties the list before Keystone reads enabled.
//
// https://github.com/pallets/werkzeug/blob/48d43973bb934b4dd918a071f88c59deea84fdf0/src/werkzeug/datastructures/multi.py#L430-L443
func TestUserListReadsRepeatedFiltersTogetherWire(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	createGrantUser(t, instance, admin, "grouped-user", "default")

	status, data := keystoneRequest(t, instance, admin, http.MethodGet,
		"/users?name__contains=grouped&enabled__contains=True&name__contains=no-such-text", "")
	unrepeated, _ := keystoneRequest(t, instance, admin, http.MethodGet,
		"/users?name__contains=grouped&enabled__contains=True", "")

	require.Equal(t, http.StatusOK, status, "%s", data)
	assert.Empty(t, listedIDs(t, data, "users"))
	assert.Equal(t, http.StatusBadRequest, unrepeated)
}

// https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/federation/backends/sql.py#L76
func TestIdentityProviderRefusesAnUnstorableAuthorizationTTLWire(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	path := "/OS-FEDERATION/identity_providers/"

	stored, data := keystoneRequest(t, instance, admin, http.MethodPut, path+"stored",
		`{"identity_provider":{"authorization_ttl":3600}}`)
	require.Equal(t, http.StatusCreated, stored, "%s", data)
	created, _ := keystoneRequest(t, instance, admin, http.MethodPut, path+"refused",
		`{"identity_provider":{"authorization_ttl":9223372036854775808}}`)
	updated, _ := keystoneRequest(t, instance, admin, http.MethodPatch, path+"stored",
		`{"identity_provider":{"authorization_ttl":9223372036854775808}}`)
	missing, _ := keystoneRequest(t, instance, admin, http.MethodGet, path+"refused", "")
	_, kept := keystoneRequest(t, instance, admin, http.MethodGet, path+"stored", "")

	assert.Equal(t, http.StatusInternalServerError, created)
	assert.Equal(t, http.StatusInternalServerError, updated)
	assert.Equal(t, http.StatusNotFound, missing)
	assert.Contains(t, string(kept), `"authorization_ttl":3600`)
}
