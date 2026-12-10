package server_test

import (
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/projects"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/roles"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/tokens"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/users"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Given these token role names, oslo.policy 6.0.1 RoleCheck compares Python
// str.lower results: ADMIN matches admin, while ADMİN becomes admi\u0307n.
// https://github.com/openstack/oslo.policy/blob/6.0.1/oslo_policy/_checks.py
// This assembled regression uses SandStack's exact-name role store; it does not
// assert how a native deployment's SQL collation treats role-name uniqueness.
func TestGophercloudIdentityRoleCheckUsesPythonLowercase(t *testing.T) {
	instance := startServer(t, "")
	admin := adminIdentityClient(t, instance)
	ctx := t.Context()

	for _, test := range []struct {
		name, roleName string
		allowed        bool
	}{
		{name: "dotted capital I is not admin", roleName: "ADMİN"},
		{name: "ASCII uppercase is admin", roleName: "ADMIN", allowed: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			alias, err := roles.Create(ctx, admin, roles.CreateOpts{Name: test.roleName}).Extract()
			require.NoError(t, err)
			require.Equal(t, test.roleName, alias.Name)
			project, err := projects.Create(ctx, admin, projects.CreateOpts{
				Name: "role-case-project-" + alias.ID, DomainID: "default",
			}).Extract()
			require.NoError(t, err)
			user, err := users.Create(ctx, admin, users.CreateOpts{
				Name: "role-case-user-" + alias.ID, DomainID: "default", Password: grantUserPassword,
			}).Extract()
			require.NoError(t, err)
			require.NoError(t, roles.Assign(ctx, admin, alias.ID, roles.AssignOpts{
				UserID: user.ID, ProjectID: project.ID,
			}).ExtractErr())

			auth := tokens.Create(ctx, admin, &tokens.AuthOptions{
				UserID: user.ID, Password: grantUserPassword, Scope: tokens.Scope{ProjectID: project.ID},
			})
			issued, err := auth.ExtractToken()
			require.NoError(t, err)
			require.NotEmpty(t, issued.ID)
			effective, err := auth.ExtractRoles()
			require.NoError(t, err)
			require.Equal(t, []tokens.Role{{ID: alias.ID, Name: test.roleName}}, effective,
				"the proof must reach policy with only the unmodified alias role")
			scope, err := auth.ExtractProject()
			require.NoError(t, err)
			require.NotNil(t, scope)
			require.Equal(t, project.ID, scope.ID)
			provider := &gophercloud.ProviderClient{HTTPClient: *instance.Client()}
			provider.SetToken(issued.ID)
			client := &gophercloud.ServiceClient{ProviderClient: provider, Endpoint: admin.Endpoint}

			created, err := roles.Create(ctx, client, roles.CreateOpts{
				Name: "role-case-probe-" + alias.ID,
			}).Extract()

			if test.allowed {
				require.NoError(t, err)
				assert.Equal(t, "role-case-probe-"+alias.ID, created.Name)
			} else {
				require.Error(t, err)
				assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)
				var denied gophercloud.ErrUnexpectedResponseCode
				require.ErrorAs(t, err, &denied)
				assert.JSONEq(t, forbiddenBody("identity:create_role"), string(denied.Body))
			}
		})
	}
}
