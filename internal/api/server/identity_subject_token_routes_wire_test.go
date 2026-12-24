package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A policy without target data validates X-Subject-Token first.
// https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/common/rbac_enforcer/enforcer.py#L432-L473
func TestPolicyWithoutTargetDataValidatesTheSubjectToken(t *testing.T) {
	instance := startServer(t, "")
	project := issueAdminToken(t, instance, "").ID
	system := issueAdminToken(t, instance, `{"scope":"system"}`).ID
	const unrecognized = "Could not recognize Fernet token"

	for _, tc := range []struct {
		name, token, method, path, body string
		checked                         bool
	}{
		{"services", project, http.MethodGet, "/services", "", true},
		{"service create", project, http.MethodPost, "/services", `{"service":{"type":"sscf"}}`, true},
		{"regions", project, http.MethodGet, "/regions", "", true},
		{"auth projects", project, http.MethodGet, "/auth/projects", "", true},
		{"roles", project, http.MethodGet, "/roles", "", true},
		{"role create", project, http.MethodPost, "/roles", `{"role":{"name":"sscf"}}`, true},
		{"projects", project, http.MethodGet, "/projects", "", true},
		{"users", project, http.MethodGet, "/users", "", true},
		{"domain create", system, http.MethodPost, "/domains", `{"domain":{"name":"sscf"}}`, true},
		{"system credentials", system, http.MethodGet, "/credentials", "", true},
		{"all trusts", project, http.MethodGet, "/OS-TRUST/trusts", "", true},
		{"role assignments", project, http.MethodGet, "/role_assignments", "", true},
		{"subtree of a project", project, http.MethodGet,
			"/role_assignments?include_subtree&scope.project.id=" + bootstrapProjectID, "", false},
		{"project credentials", project, http.MethodGet, "/credentials", "", false},
		{"default domain", project, http.MethodGet, "/domains/default", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, subject := range []struct{ value, message string }{
				{"not-a-token", unrecognized}, {"", "No token in the request"},
			} {
				status, _, data := request(t, instance, tc.method, identityPath+tc.path, tc.body, map[string]string{
					"X-Auth-Token": tc.token, "X-Subject-Token": subject.value,
				})

				if tc.checked {
					assert.Equal(t, http.StatusNotFound, status, "%s", data)
					assert.Equal(t, subject.message, identityErrorMessage(t, data))
				} else {
					assert.Equal(t, http.StatusOK, status, "%s", data)
				}
			}
		})
	}
}

func TestUsableSubjectTokenLeavesOtherRoutesUnchanged(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID

	status, _, data := request(t, instance, http.MethodGet, identityPath+"/services", "", map[string]string{
		"X-Auth-Token": admin, "X-Subject-Token": admin,
	})
	require.Equal(t, http.StatusOK, status, "%s", data)

	status, _, data = request(t, instance, http.MethodGet, identityPath+"/services", "", map[string]string{
		"X-Auth-Token": "not-a-token", "X-Subject-Token": "not-a-token",
	})

	assert.Equal(t, http.StatusUnauthorized, status, "%s", data)
}
