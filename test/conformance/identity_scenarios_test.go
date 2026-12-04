package conformance

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/applicationcredentials"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/catalog"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/credentials"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/domains"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/ec2credentials"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/endpoints"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/groups"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/policies"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/projects"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/regions"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/roles"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/services"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/tokens"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/users"
	"github.com/gophercloud/gophercloud/v2/pagination"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func identityTokenCatalog(t *testing.T, env *Env) {
	primary := env.Primary()
	identity := primary.Identity()
	credentials := primary.Credentials()

	issued := tokens.Create(env.Ctx(), identity, &credentials.Auth)
	require.NoError(t, issued.Err)
	tokenID, err := issued.ExtractTokenID()
	require.NoError(t, err)
	user, err := issued.ExtractUser()
	require.NoError(t, err)
	project, err := issued.ExtractProject()
	require.NoError(t, err)
	roles, err := issued.ExtractRoles()
	require.NoError(t, err)

	assert.NotEmpty(t, tokenID)
	assert.Equal(t, primary.UserID(), user.ID)
	assert.Equal(t, primary.ProjectID(), project.ID)
	assert.Contains(t, tokenRoleNames(roles), "member")
	assert.Contains(t, tokenRoleNames(roles), "reader")

	pages, err := catalog.List(identity).AllPages(env.Ctx())
	require.NoError(t, err)
	entries, err := catalog.ExtractServiceCatalog(pages)
	require.NoError(t, err)

	types := map[string]bool{}
	for _, entry := range entries {
		types[entry.Type] = true
	}
	for _, required := range []string{"identity", "compute", "image", "network"} {
		assert.True(t, types[required], "catalog lacks %s", required)
	}

	pages, err = projects.ListAvailable(identity).AllPages(env.Ctx())
	require.NoError(t, err)
	available, err := projects.ExtractProjects(pages)
	require.NoError(t, err)

	var projectIDs []string
	for _, listed := range available {
		projectIDs = append(projectIDs, listed.ID)
	}
	assert.Contains(t, projectIDs, primary.ProjectID())

	inspected := tokens.Get(env.Ctx(), identity, tokenID)
	inspectedUser, err := inspected.ExtractUser()
	require.NoError(t, err)
	assert.Equal(t, primary.UserID(), inspectedUser.ID)
	valid, err := tokens.Validate(env.Ctx(), identity, tokenID)
	require.NoError(t, err)
	assert.True(t, valid)

	self, err := users.Get(env.Ctx(), identity, primary.UserID()).Extract()
	require.NoError(t, err)
	assert.Equal(t, primary.UserID(), self.ID)
	own, err := projects.Get(env.Ctx(), identity, primary.ProjectID()).Extract()
	require.NoError(t, err)
	assert.Equal(t, primary.ProjectID(), own.ID)
	pages, err = users.ListProjects(identity, primary.UserID()).AllPages(env.Ctx())
	require.NoError(t, err)
	memberships, err := projects.ExtractProjects(pages)
	require.NoError(t, err)
	projectIDs = nil
	for _, listed := range memberships {
		projectIDs = append(projectIDs, listed.ID)
	}
	assert.Contains(t, projectIDs, primary.ProjectID())

	require.NoError(t, tokens.Revoke(env.Ctx(), identity, tokenID).Err)
	valid, err = tokens.Validate(env.Ctx(), identity, tokenID)
	assert.NoError(t, err)
	assert.False(t, valid)
	_, err = tokens.Get(env.Ctx(), identity, tokenID).ExtractUser()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
}

func identityApplicationCredentials(t *testing.T, env *Env) {
	primary := env.Primary()
	identity := primary.Identity()
	userID := primary.UserID()
	expiresAt := time.Date(2099, time.January, 1, 0, 0, 0, 0, time.UTC)

	created, err := applicationcredentials.Create(env.Ctx(), identity, userID, applicationcredentials.CreateOpts{
		Name:        env.Name("appcred"),
		Description: "conformance application credential",
		Roles:       []applicationcredentials.Role{{Name: "member"}},
		ExpiresAt:   &expiresAt,
	}).Extract()
	require.NoError(t, err)
	env.Cleanup("delete application credential", func(ctx context.Context) error {
		return applicationcredentials.Delete(ctx, identity, userID, created.ID).ExtractErr()
	})
	readerOnly, err := applicationcredentials.Create(env.Ctx(), identity, userID, applicationcredentials.CreateOpts{
		Name:  env.Name("appcred-reader"),
		Roles: []applicationcredentials.Role{{Name: "reader"}},
	}).Extract()
	require.NoError(t, err)
	env.Cleanup("delete reader application credential", func(ctx context.Context) error {
		return applicationcredentials.Delete(ctx, identity, userID, readerOnly.ID).ExtractErr()
	})

	assert.ElementsMatch(t, []string{"member", "reader"}, credentialRoleNames(created.Roles))
	assert.Equal(t, []string{"reader"}, credentialRoleNames(readerOnly.Roles))

	read, err := applicationcredentials.Get(env.Ctx(), identity, userID, created.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, created.Name, read.Name)
	pages, err := applicationcredentials.List(identity, userID, applicationcredentials.ListOpts{
		Name: created.Name,
	}).AllPages(env.Ctx())
	require.NoError(t, err)
	listed, err := applicationcredentials.ExtractApplicationCredentials(pages)
	require.NoError(t, err)
	require.Len(t, listed, 1)
	assert.Equal(t, created.ID, listed[0].ID)

	delegated := tokens.Create(env.Ctx(), identity, &tokens.AuthOptions{
		ApplicationCredentialID:     readerOnly.ID,
		ApplicationCredentialSecret: readerOnly.Secret,
	})
	require.NoError(t, delegated.Err)
	delegatedRoles, err := delegated.ExtractRoles()
	require.NoError(t, err)
	assert.Equal(t, []string{"reader"}, tokenRoleNames(delegatedRoles))

	_, err = applicationcredentials.Create(env.Ctx(), identity, userID, applicationcredentials.CreateOpts{
		Name:  env.Name("appcred-unknown"),
		Roles: []applicationcredentials.Role{{Name: env.Name("missing-role")}},
	}).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
	_, err = applicationcredentials.Create(env.Ctx(), identity, userID, applicationcredentials.CreateOpts{
		Name: created.Name,
	}).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusConflict), "%v", err)

	require.NoError(t, applicationcredentials.Delete(env.Ctx(), identity, userID, created.ID).ExtractErr())
	_, err = applicationcredentials.Get(env.Ctx(), identity, userID, created.ID).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
}

func identityEC2Credentials(t *testing.T, env *Env) {
	primary := env.Primary()
	identity := primary.Identity()
	userID := primary.UserID()

	created, err := ec2credentials.Create(env.Ctx(), identity, userID, ec2credentials.CreateOpts{
		TenantID: primary.ProjectID(),
	}).Extract()
	require.NoError(t, err)
	env.Cleanup("delete EC2 credential", func(ctx context.Context) error {
		return ec2credentials.Delete(ctx, identity, userID, created.Access).ExtractErr()
	})

	assert.Equal(t, userID, created.UserID)
	assert.Equal(t, primary.ProjectID(), created.TenantID)
	assert.NotEmpty(t, created.Secret)

	read, err := ec2credentials.Get(env.Ctx(), identity, userID, created.Access).Extract()
	require.NoError(t, err)
	assert.Equal(t, created.Access, read.Access)

	require.NoError(t, ec2credentials.Delete(env.Ctx(), identity, userID, created.Access).ExtractErr())
	_, err = ec2credentials.Get(env.Ctx(), identity, userID, created.Access).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
}

func identityErrors(t *testing.T, env *Env) {
	primary := env.Primary()
	alt := env.Alt()
	identity := primary.Identity()

	wrongPassword := primary.Credentials().Auth
	wrongPassword.Password = env.Name("wrong-password")
	wrongPassword.TokenID = ""
	err := tokens.Create(env.Ctx(), identity, &wrongPassword).Err
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusUnauthorized), "%v", err)

	foreignScope := primary.Credentials().Auth
	foreignScope.TokenID = ""
	foreignScope.TenantName = ""
	foreignScope.TenantID = alt.ProjectID()
	foreignScope.Scope = nil
	err = tokens.Create(env.Ctx(), identity, &foreignScope).Err
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusUnauthorized), "%v", err)

	_, err = users.Get(env.Ctx(), identity, alt.UserID()).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)
	_, err = projects.Get(env.Ctx(), identity, alt.ProjectID()).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)
	_, err = users.ListProjects(identity, alt.UserID()).AllPages(env.Ctx())
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)
	_, err = applicationcredentials.List(identity, alt.UserID(), nil).AllPages(env.Ctx())
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)
	_, err = applicationcredentials.Create(env.Ctx(), identity, alt.UserID(), applicationcredentials.CreateOpts{
		Name: env.Name("foreign-appcred"),
	}).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)
}

func tokenRoleNames(roles []tokens.Role) []string {
	names := make([]string, 0, len(roles))
	for _, role := range roles {
		names = append(names, role.Name)
	}
	return names
}

func credentialRoleNames(roles []applicationcredentials.Role) []string {
	names := make([]string, 0, len(roles))
	for _, role := range roles {
		names = append(names, role.Name)
	}
	return names
}

func identityTokenScopes(t *testing.T, env *Env) {
	primary := env.Primary()
	alt := env.Alt()
	identity := primary.Identity()

	unscopedOptions := passwordOptions(primary, nil)
	unscoped := tokens.Create(env.Ctx(), identity, &unscopedOptions)
	require.NoError(t, unscoped.Err)
	unscopedID, err := unscoped.ExtractTokenID()
	require.NoError(t, err)
	env.Alias(unscopedID, "unscoped-token")
	unscopedClient := identityClientWithToken(identity, unscopedID)
	inspected, err := tokens.Get(env.Ctx(), identity, unscopedID).ExtractToken()
	require.NoError(t, err)
	_, err = tokens.Get(env.Ctx(), identity, unscopedID).ExtractProject()
	require.NoError(t, err)

	assert.NotEmpty(t, inspected.ExpiresAt)
	_, err = catalog.List(unscopedClient).AllPages(env.Ctx())
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)
	self, err := users.Get(env.Ctx(), unscopedClient, primary.UserID()).Extract()
	require.NoError(t, err)
	assert.Equal(t, primary.UserID(), self.ID)
	_, err = projects.Get(env.Ctx(), unscopedClient, primary.ProjectID()).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)
	pages, err := projects.ListAvailable(unscopedClient).AllPages(env.Ctx())
	require.NoError(t, err)
	available, err := projects.ExtractProjects(pages)
	require.NoError(t, err)
	assert.NotEmpty(t, available)
	var system map[string]any
	_, err = unscopedClient.Get(env.Ctx(), unscopedClient.ServiceURL("auth", "system"), &system, nil)
	require.NoError(t, err)
	_, err = unscopedClient.Get(env.Ctx(), unscopedClient.ServiceURL("auth", "domains"), &system, nil)
	require.NoError(t, err)

	rescoped := tokens.Create(env.Ctx(), identity, &tokens.AuthOptions{
		TokenID: unscopedID,
		Scope:   tokens.Scope{ProjectID: primary.ProjectID()},
	})
	require.NoError(t, rescoped.Err)
	project, err := rescoped.ExtractProject()
	require.NoError(t, err)
	assert.Equal(t, primary.ProjectID(), project.ID)
	rescopedID, err := rescoped.ExtractTokenID()
	require.NoError(t, err)
	env.Alias(rescopedID, "rescoped-token")

	var withoutCatalog map[string]map[string]any
	_, err = identity.Get(env.Ctx(), identity.ServiceURL("auth", "tokens")+"?nocatalog", &withoutCatalog,
		&gophercloud.RequestOpts{MoreHeaders: map[string]string{"X-Subject-Token": rescopedID}})
	require.NoError(t, err)
	assert.NotContains(t, withoutCatalog["token"], "catalog")
	var allowExpired map[string]map[string]any
	_, err = identity.Get(env.Ctx(), identity.ServiceURL("auth", "tokens")+"?allow_expired=1", &allowExpired,
		&gophercloud.RequestOpts{MoreHeaders: map[string]string{"X-Subject-Token": rescopedID}})
	require.NoError(t, err)
	assert.Contains(t, allowExpired["token"], "catalog")

	foreign := tokens.Create(env.Ctx(), identity, &tokens.AuthOptions{
		TokenID: rescopedID,
		Scope:   tokens.Scope{ProjectID: alt.ProjectID()},
	})
	assert.True(t, gophercloud.ResponseCodeIs(foreign.Err, http.StatusUnauthorized), "%v", foreign.Err)
	for _, scope := range []gophercloud.AuthScope{
		{DomainID: "default"},
		{System: true},
		{TrustID: env.Name("trust")},
		{ProjectName: env.Name("missing-project"), DomainID: "default"},
	} {
		options := passwordOptions(primary, &scope)
		err := tokens.Create(env.Ctx(), identity, &options).Err
		assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusUnauthorized), "%+v: %v", scope, err)
	}
	err = tokens.Create(env.Ctx(), identity, &tokens.AuthOptions{
		TokenID: unscopedID,
		Scope:   tokens.Scope{DomainID: "default"},
	}).Err
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusUnauthorized), "%v", err)

	password := primary.Credentials().Auth.Password
	for _, scope := range []map[string]any{
		{},
		{"project": map[string]any{"id": primary.ProjectID()}, "domain": map[string]any{"id": "default"}},
		{"project": map[string]any{}},
		{"domain": map[string]any{}},
		{"OS-TRUST:trust": map[string]any{}},
	} {
		body := map[string]any{"auth": map[string]any{
			"identity": map[string]any{
				"methods": []string{"password"},
				"password": map[string]any{"user": map[string]any{
					"id": primary.UserID(), "password": password,
				}},
			},
			"scope": scope,
		}}
		_, err := identity.Post(env.Ctx(), identity.ServiceURL("auth", "tokens"), body, nil, &gophercloud.RequestOpts{
			OkCodes: []int{http.StatusCreated},
		})
		assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusBadRequest), "%v: %v", scope, err)
	}

	require.NoError(t, tokens.Revoke(env.Ctx(), identity, rescopedID).Err)
	require.NoError(t, tokens.Revoke(env.Ctx(), identity, unscopedID).Err)
}

func identityMemberPolicy(t *testing.T, env *Env) {
	primary := env.Primary()
	alt := env.Alt()
	identity := primary.Identity()
	held, err := tokens.Get(env.Ctx(), identity, identity.Token()).ExtractRoles()
	require.NoError(t, err)
	require.NotEmpty(t, held)

	forbiddenPages := map[string]pagination.Pager{
		"roles":            roles.List(identity, nil),
		"role assignments": roles.ListAssignments(identity, roles.ListAssignmentsOpts{UserID: primary.UserID()}),
		"domains":          domains.List(identity, nil),
		"projects":         projects.List(identity, nil),
		"users":            users.List(identity, nil),
		"groups":           groups.List(identity, nil),
		"services":         services.List(identity, nil),
		"endpoints":        endpoints.List(identity, nil),
		"policies":         policies.List(identity, nil),
	}
	for _, name := range []string{
		"roles", "role assignments", "domains", "projects", "users", "groups", "services", "endpoints", "policies",
	} {
		_, err := forbiddenPages[name].AllPages(env.Ctx())
		assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%s: %v", name, err)
	}
	_, err = roles.ListRoleInferenceRules(env.Ctx(), identity).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)
	_, err = projects.Create(env.Ctx(), identity, projects.CreateOpts{Name: env.Name("project")}).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)
	_, err = roles.Get(env.Ctx(), identity, held[0].ID).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)
	_, err = roles.Get(env.Ctx(), identity, env.Name("missing-role")).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
	_, err = groups.Get(env.Ctx(), identity, env.Name("missing-group")).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)
	_, err = services.Get(env.Ctx(), identity, env.Name("missing-service")).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)

	for _, role := range []string{"admin", "manager", "service"} {
		_, err := applicationcredentials.Create(env.Ctx(), identity, primary.UserID(), applicationcredentials.CreateOpts{
			Name:  env.Name("appcred-" + role),
			Roles: []applicationcredentials.Role{{Name: role}},
		}).Extract()
		assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusBadRequest), "%s: %v", role, err)
	}

	pages, err := regions.List(identity, nil).AllPages(env.Ctx())
	require.NoError(t, err)
	listedRegions, err := regions.ExtractRegions(pages)
	require.NoError(t, err)
	require.NotEmpty(t, listedRegions)
	region, err := regions.Get(env.Ctx(), identity, listedRegions[0].ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, listedRegions[0].ID, region.ID)
	_, err = regions.Get(env.Ctx(), identity, env.Name("region")).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)

	pages, err = users.ListGroups(identity, primary.UserID()).AllPages(env.Ctx())
	require.NoError(t, err)
	memberships, err := groups.ExtractGroups(pages)
	require.NoError(t, err)
	assert.Empty(t, memberships)
	_, err = users.ListGroups(identity, alt.UserID()).AllPages(env.Ctx())
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)

	tags, err := projects.ListTags(env.Ctx(), identity, primary.ProjectID()).Extract()
	require.NoError(t, err)
	assert.Empty(t, tags.Tags)
	_, err = projects.ListTags(env.Ctx(), identity, alt.ProjectID()).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)

	own, err := domains.Get(env.Ctx(), identity, "default").Extract()
	require.NoError(t, err)
	assert.Equal(t, "default", own.ID)
	_, err = domains.Get(env.Ctx(), identity, env.Name("domain")).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)
}

func identityCredentials(t *testing.T, env *Env) {
	primary := env.Primary()
	alt := env.Alt()
	identity := primary.Identity()
	altIdentity := alt.Identity()

	created, err := ec2credentials.Create(env.Ctx(), identity, primary.UserID(), ec2credentials.CreateOpts{
		TenantID: primary.ProjectID(),
	}).Extract()
	require.NoError(t, err)
	env.Cleanup("delete EC2 credential", func(ctx context.Context) error {
		err := ec2credentials.Delete(ctx, identity, primary.UserID(), created.Access).ExtractErr()
		if gophercloud.ResponseCodeIs(err, http.StatusNotFound) {
			return nil
		}
		return err
	})

	listed := listCredentials(t, env, identity, credentials.ListOpts{Type: "ec2", UserID: primary.UserID()})
	require.Len(t, listed, 1)
	assert.Equal(t, primary.UserID(), listed[0].UserID)
	assert.Equal(t, primary.ProjectID(), listed[0].ProjectID)
	assert.Equal(t, "ec2", listed[0].Type)
	assert.Contains(t, listed[0].Blob, created.Access)
	assert.Len(t, listCredentials(t, env, identity, credentials.ListOpts{}), 1)
	assert.Empty(t, listCredentials(t, env, identity, credentials.ListOpts{Type: "totp"}))
	assert.Empty(t, listCredentials(t, env, altIdentity, credentials.ListOpts{}))

	read, err := credentials.Get(env.Ctx(), identity, listed[0].ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, listed[0].Blob, read.Blob)
	_, err = credentials.Get(env.Ctx(), altIdentity, listed[0].ID).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)
	_, err = credentials.Get(env.Ctx(), identity, env.Name("credential")).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)
	err = credentials.Delete(env.Ctx(), altIdentity, listed[0].ID).ExtractErr()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)

	require.NoError(t, credentials.Delete(env.Ctx(), identity, listed[0].ID).ExtractErr())
	_, err = ec2credentials.Get(env.Ctx(), identity, primary.UserID(), created.Access).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
	assert.Empty(t, listCredentials(t, env, identity, credentials.ListOpts{}))
}

func listCredentials(
	t *testing.T, env *Env, client *gophercloud.ServiceClient, opts credentials.ListOpts,
) []credentials.Credential {
	t.Helper()
	pages, err := credentials.List(client, opts).AllPages(env.Ctx())
	require.NoError(t, err)
	listed, err := credentials.ExtractCredentials(pages)
	require.NoError(t, err)
	return listed
}

func passwordOptions(session *Session, scope *gophercloud.AuthScope) gophercloud.AuthOptions {
	options := session.Credentials().Auth
	options.TokenID = ""
	options.TenantID = ""
	options.TenantName = ""
	options.Scope = scope
	return options
}

func identityClientWithToken(base *gophercloud.ServiceClient, token string) *gophercloud.ServiceClient {
	provider := &gophercloud.ProviderClient{
		IdentityBase:     base.IdentityBase,
		IdentityEndpoint: base.IdentityEndpoint,
		HTTPClient:       base.HTTPClient,
	}
	provider.SetToken(token)
	return &gophercloud.ServiceClient{
		ProviderClient: provider,
		Endpoint:       base.Endpoint,
		ResourceBase:   base.ResourceBase,
		Type:           base.Type,
	}
}
