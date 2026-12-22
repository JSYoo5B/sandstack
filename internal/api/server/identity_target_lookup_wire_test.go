package server_test

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestKeystoneMissingTargetsByRoleOverHTTP(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	manager := createGrantResource(t, instance, admin, "user",
		fmt.Sprintf(`{"user":{"name":"domain-manager","password":%q}}`, grantUserPassword))
	managerRole := createGrantResource(t, instance, admin, "role", `{"role":{"name":"auditor"}}`)
	status, data := keystoneRequest(t, instance, admin, http.MethodPut,
		"/domains/default/users/"+manager+"/roles/"+managerRole, "")
	require.Equal(t, http.StatusNoContent, status, "%s", data)
	status, domainToken, data := scopedUserToken(t, instance, manager, `{"domain":{"id":"default"}}`)
	require.Equal(t, http.StatusCreated, status, "%s", data)

	for name, token := range map[string]string{
		"project member": memberProjectToken(t, instance),
		"domain user":    domainToken,
		"administrator":  admin,
	} {
		for _, test := range []struct{ method, path, body string }{
			{http.MethodPatch, "/domains/missing", `{"domain":{"description":"x"}}`},
			{http.MethodDelete, "/domains/missing", ""},
			{http.MethodDelete, "/groups/missing", ""},
			{http.MethodPatch, "/limits/missing", `{"limit":{"description":"x"}}`},
			{http.MethodDelete, "/limits/missing", ""},
			{http.MethodGet, "/roles/missing", ""},
		} {
			status, data := keystoneRequest(t, instance, token, test.method, test.path, test.body)

			assert.Equal(t, http.StatusNotFound, status, "%s %s %s: %s", name, test.method, test.path, data)
		}
	}
}
