package conformance

import (
	"context"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/endpoints"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/policies"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/projectendpoints"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/projects"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/regions"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/roles"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/services"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/tokens"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/users"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type scenarioEndpoint struct {
	serviceID, endpointID, regionID string
}

func createScenarioEndpoint(t *testing.T, env *Env, label string) scenarioEndpoint {
	t.Helper()
	identity := env.Admin().Identity()
	ctx := env.Ctx()
	regionID := env.Name(label + "-region")
	service, err := services.Create(ctx, identity, services.CreateOpts{
		Type: env.Name(label + "-type"), Name: env.Name(label),
	}).Extract()
	require.NoError(t, err)
	env.Alias(service.ID, label+"-service")
	env.Cleanup("service "+service.ID, func(ctx context.Context) error {
		return services.Delete(ctx, identity, service.ID).ExtractErr()
	})
	env.Cleanup("region "+regionID, func(ctx context.Context) error {
		return regions.Delete(ctx, identity, regionID).ExtractErr()
	})
	endpoint, err := endpoints.Create(ctx, identity, endpoints.CreateOpts{
		Availability: gophercloud.AvailabilityPublic, Region: regionID, ServiceID: service.ID,
		URL: "https://" + label + ".example.test/v1",
	}).Extract()
	require.NoError(t, err)
	env.Alias(endpoint.ID, label+"-endpoint")
	env.Cleanup("endpoint "+endpoint.ID, func(ctx context.Context) error {
		return endpoints.Delete(ctx, identity, endpoint.ID).ExtractErr()
	})
	return scenarioEndpoint{serviceID: service.ID, endpointID: endpoint.ID, regionID: regionID}
}

func scenarioStatus(env *Env, client *gophercloud.ServiceClient, method string, path ...string) error {
	url := client.ServiceURL(path...)
	opts := &gophercloud.RequestOpts{OkCodes: []int{http.StatusOK, http.StatusNoContent}}
	var err error
	switch method {
	case http.MethodPut:
		_, err = client.Put(env.Ctx(), url, nil, nil, opts)
	case http.MethodDelete:
		_, err = client.Delete(env.Ctx(), url, opts)
	default:
		var body map[string]any
		_, err = client.Get(env.Ctx(), url, &body, opts)
	}
	return err
}

func identityEndpointFilter(t *testing.T, env *Env) {
	admin := env.Admin()
	identity := admin.Identity()
	ctx := env.Ctx()
	filtered := createScenarioEndpoint(t, env, "filtered")
	project := createScenarioProject(t, env, projects.CreateOpts{Name: env.Name("filter-project")}, "filter-project")
	password := env.Name("password")
	user, err := users.Create(ctx, identity, users.CreateOpts{
		Name: env.Name("filter-user"), DomainID: project.DomainID, Password: password,
	}).Extract()
	require.NoError(t, err)
	env.Alias(user.ID, "filter-user")
	env.Cleanup("user "+user.ID, func(ctx context.Context) error {
		return users.Delete(ctx, identity, user.ID).ExtractErr()
	})
	require.NoError(t, roles.Assign(ctx, identity, admin.memberRoleID(t), roles.AssignOpts{
		UserID: user.ID, ProjectID: project.ID,
	}).ExtractErr())

	require.NoError(t, projectendpoints.Create(ctx, identity, project.ID, filtered.endpointID).ExtractErr())
	pages, err := projectendpoints.List(identity, project.ID).AllPages(ctx)
	require.NoError(t, err)
	listed, err := projectendpoints.ExtractEndpoints(pages)
	require.NoError(t, err)
	require.Len(t, listed, 1)
	assert.Equal(t, filtered.regionID, listed[0].Region)
	assert.NoError(t, scenarioStatus(env, identity, http.MethodGet,
		"OS-EP-FILTER", "projects", project.ID, "endpoints", filtered.endpointID))
	err = projectendpoints.Create(ctx, identity, project.ID, filtered.endpointID).ExtractErr()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusConflict), "%v", err)
	assert.NoError(t, scenarioStatus(env, identity, http.MethodGet,
		"OS-EP-FILTER", "endpoints", filtered.endpointID, "projects"))

	var userToken string
	env.Quietly(func() {
		provider, err := openstack.AuthenticatedClient(ctx, gophercloud.AuthOptions{
			IdentityEndpoint: admin.Credentials().Auth.IdentityEndpoint,
			UserID:           user.ID,
			Password:         password,
			Scope:            &gophercloud.AuthScope{ProjectID: project.ID},
		})
		require.NoError(t, err)
		userToken = provider.Token()
	})
	catalog, err := tokens.Get(ctx, identity, userToken).ExtractServiceCatalog()
	require.NoError(t, err)
	require.Len(t, catalog.Entries, 1)
	assert.Equal(t, filtered.serviceID, catalog.Entries[0].ID)
	require.NoError(t, projectendpoints.Delete(ctx, identity, project.ID, filtered.endpointID).ExtractErr())

	var created struct {
		Group struct {
			ID string `json:"id"`
		} `json:"endpoint_group"`
	}
	_, err = identity.Post(ctx, identity.ServiceURL("OS-EP-FILTER", "endpoint_groups"), map[string]any{
		"endpoint_group": map[string]any{
			"name": env.Name("endpoint-group"), "filters": map[string]any{"service_id": filtered.serviceID},
		},
	}, &created, &gophercloud.RequestOpts{OkCodes: []int{http.StatusCreated}})
	require.NoError(t, err)
	groupID := created.Group.ID
	env.Alias(groupID, "endpoint-group")
	env.Cleanup("endpoint group "+groupID, func(ctx context.Context) error {
		_, err := identity.Delete(ctx, identity.ServiceURL("OS-EP-FILTER", "endpoint_groups", groupID), nil)
		return err
	})
	require.NoError(t, scenarioStatus(env, identity, http.MethodPut,
		"OS-EP-FILTER", "endpoint_groups", groupID, "projects", project.ID))
	assert.NoError(t, scenarioStatus(env, identity, http.MethodGet,
		"OS-EP-FILTER", "endpoint_groups", groupID, "projects", project.ID))
	assert.NoError(t, scenarioStatus(env, identity, http.MethodGet,
		"OS-EP-FILTER", "endpoint_groups", groupID, "endpoints"))
	assert.NoError(t, scenarioStatus(env, identity, http.MethodGet,
		"OS-EP-FILTER", "projects", project.ID, "endpoint_groups"))
	pages, err = projectendpoints.List(identity, project.ID).AllPages(ctx)
	require.NoError(t, err)
	listed, err = projectendpoints.ExtractEndpoints(pages)
	require.NoError(t, err)
	require.Len(t, listed, 1)
	assert.Equal(t, filtered.endpointID, listed[0].ID)
	catalog, err = tokens.Get(ctx, identity, userToken).ExtractServiceCatalog()
	require.NoError(t, err)
	assert.Len(t, catalog.Entries, 1)

	_, err = identity.Post(ctx, identity.ServiceURL("OS-EP-FILTER", "endpoint_groups"), map[string]any{
		"endpoint_group": map[string]any{"name": env.Name("empty-group"), "filters": map[string]any{}},
	}, nil, &gophercloud.RequestOpts{OkCodes: []int{http.StatusCreated}})
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusBadRequest), "%v", err)
	err = scenarioStatus(env, env.Primary().Identity(), http.MethodGet, "OS-EP-FILTER", "endpoint_groups")
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)
	err = scenarioStatus(env, identity, http.MethodGet,
		"OS-EP-FILTER", "projects", project.ID, "endpoints", filtered.endpointID)
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)

	require.NoError(t, scenarioStatus(env, identity, http.MethodDelete,
		"OS-EP-FILTER", "endpoint_groups", groupID, "projects", project.ID))
	err = scenarioStatus(env, identity, http.MethodGet,
		"OS-EP-FILTER", "endpoint_groups", groupID, "projects", project.ID)
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
	require.NoError(t, scenarioStatus(env, identity, http.MethodDelete, "OS-EP-FILTER", "endpoint_groups", groupID))
}

func identityPolicies(t *testing.T, env *Env) {
	identity := env.Admin().Identity()
	ctx := env.Ctx()
	policyType := env.Name("policy-type")
	associated := createScenarioEndpoint(t, env, "policy")

	policy, err := policies.Create(ctx, identity, policies.CreateOpts{
		Type: policyType, Blob: []byte(`{"default": ""}`), Extra: map[string]any{"description": "rules"},
	}).Extract()
	require.NoError(t, err)
	env.Alias(policy.ID, "policy")
	env.Cleanup("policy "+policy.ID, func(ctx context.Context) error {
		return policies.Delete(ctx, identity, policy.ID).ExtractErr()
	})
	pages, err := policies.List(identity, policies.ListOpts{Type: policyType}).AllPages(ctx)
	require.NoError(t, err)
	listed, err := policies.ExtractPolicies(pages)
	require.NoError(t, err)
	require.Len(t, listed, 1)
	assert.Equal(t, "rules", listed[0].Extra["description"])
	updated, err := policies.Update(ctx, identity, policy.ID, policies.UpdateOpts{Blob: []byte("{}")}).Extract()
	require.NoError(t, err)
	assert.Equal(t, "{}", updated.Blob)
	_, err = policies.List(env.Primary().Identity(), policies.ListOpts{Type: policyType}).AllPages(ctx)
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)

	association := []string{
		"policies", policy.ID, "OS-ENDPOINT-POLICY", "services", associated.serviceID,
		"regions", associated.regionID,
	}
	err = scenarioStatus(env, identity, http.MethodGet, "endpoints", associated.endpointID,
		"OS-ENDPOINT-POLICY", "policy")
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
	require.NoError(t, scenarioStatus(env, identity, http.MethodPut, association...))
	assert.NoError(t, scenarioStatus(env, identity, http.MethodGet, association...))
	err = scenarioStatus(env, identity, http.MethodGet, association[:5]...)
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
	assert.NoError(t, scenarioStatus(env, identity, http.MethodGet,
		"policies", policy.ID, "OS-ENDPOINT-POLICY", "endpoints"))
	var resolved struct {
		Policy struct {
			ID string `json:"id"`
		} `json:"policy"`
	}
	_, err = identity.Get(ctx, identity.ServiceURL("endpoints", associated.endpointID, "OS-ENDPOINT-POLICY", "policy"),
		&resolved, nil)
	require.NoError(t, err)
	assert.Equal(t, policy.ID, resolved.Policy.ID)
	require.NoError(t, scenarioStatus(env, identity, http.MethodDelete, association...))
	err = scenarioStatus(env, identity, http.MethodGet, association...)
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)

	require.NoError(t, policies.Delete(ctx, identity, policy.ID).ExtractErr())
	_, err = policies.Get(ctx, identity, policy.ID).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
}
