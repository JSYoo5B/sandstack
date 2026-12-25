package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/server/flask/common.py#L783-L854
// https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/server/flask/application.py#L176-L208
func TestKeystoneInexactComparatorsOnEnabledWire(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	user := createGrantUser(t, instance, admin, "enabled-comparator", "default")
	group := createGrantResource(t, instance, admin, "group", `{"group":{"name":"enabled-comparator"}}`)
	for _, path := range []string{
		"/groups/" + group + "/users/" + user,
		"/projects/" + bootstrapProjectID + "/users/" + user + "/roles/" + adminRoleID,
	} {
		status, data := keystoneRequest(t, instance, admin, http.MethodPut, path, "")
		require.Equal(t, http.StatusNoContent, status, "%s", data)
	}

	for path, collection := range map[string]string{
		"/users":                       "users",
		"/groups/" + group + "/users":  "users",
		"/projects":                    "projects",
		"/users/" + user + "/projects": "projects",
		"/domains":                     "domains",
	} {
		for comparator, want := range map[string]int{
			"contains":   http.StatusBadRequest,
			"startswith": http.StatusInternalServerError,
			"unknown":    http.StatusOK,
		} {
			status, data := keystoneRequest(t, instance, admin, http.MethodGet,
				path+"?enabled__"+comparator+"=True", "")

			assert.Equal(t, want, status, "%s %s: %s", path, comparator, data)
			if status == http.StatusOK {
				assert.NotEmpty(t, listedIDs(t, data, collection), "%s %s", path, comparator)
			}
		}
	}

	status, data := keystoneRequest(t, instance, admin, http.MethodGet,
		"/users?enabled__contains=True&name=no-such-user", "")
	require.Equal(t, http.StatusOK, status, "%s", data)
	assert.Empty(t, listedIDs(t, data, "users"))
}
