package server_test

import (
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/domains"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/limits"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/projects"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/registeredlimits"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/services"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/limit/backends/sql.py#L164-L174
// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/limit/backends/sql.py#L285-L292
func TestGophercloudManagesProjectAndDomainLimitsWithRegistrationReferences(t *testing.T) {
	instance := startServer(t, "")
	client := domainAdminClient(t, instance, false)
	member := authenticate(t, instance)
	memberProject := tokenProjectID(t, member)
	service, err := services.Create(t.Context(), client, services.CreateOpts{
		Type: "limit-test", Name: "owned limit service",
	}).Extract()
	require.NoError(t, err)
	registered, err := registeredlimits.BatchCreate(t.Context(), client, registeredlimits.BatchCreateOpts{
		{ServiceID: service.ID, ResourceName: "resource_count", DefaultLimit: 100},
	}).Extract()
	require.NoError(t, err)
	require.Len(t, registered, 1)
	project, err := projects.Create(t.Context(), client, projects.CreateOpts{
		DomainID: "default", Name: "owned limit project",
	}).Extract()
	require.NoError(t, err)
	domain, err := domains.Create(t.Context(), client, domains.CreateOpts{Name: "owned limit domain"}).Extract()
	require.NoError(t, err)
	created, err := limits.BatchCreate(t.Context(), client, limits.BatchCreateOpts{
		{
			ServiceID: service.ID, ResourceName: "resource_count", ProjectID: memberProject,
			ResourceLimit: 4, Description: "own%2F+limit",
		},
		{
			ServiceID: service.ID, ResourceName: "resource_count", ProjectID: project.ID,
			ResourceLimit: 5, Description: "other project",
		},
		{
			ServiceID: service.ID, ResourceName: "resource_count", DomainID: domain.ID,
			ResourceLimit: 30, Description: "domain limit",
		},
	}).Extract()
	require.NoError(t, err)
	require.Len(t, created, 3)
	var own, other, domainLimit limits.Limit
	for _, limit := range created {
		require.Regexp(t, keystoneID, limit.ID)
		switch {
		case limit.ProjectID == memberProject:
			own = limit
		case limit.ProjectID == project.ID:
			other = limit
		case limit.DomainID == domain.ID:
			domainLimit = limit
		}
	}
	expected := func(id, projectID, domainID string, value int, description string) limits.Limit {
		return limits.Limit{
			ID: id, ServiceID: service.ID, ResourceName: "resource_count",
			ProjectID: projectID, DomainID: domainID, ResourceLimit: value, Description: description,
			Links: map[string]any{"self": client.ServiceURL("limits", id)},
		}
	}
	require.NotEmpty(t, own.ID)
	require.NotEmpty(t, other.ID)
	require.NotEmpty(t, domainLimit.ID)
	wantOwn := expected(own.ID, memberProject, "", 4, "own%2F+limit")
	wantOther := expected(other.ID, project.ID, "", 5, "other project")
	wantDomain := expected(domainLimit.ID, "", domain.ID, 30, "domain limit")
	assert.ElementsMatch(t, []limits.Limit{wantOwn, wantOther, wantDomain}, created)
	list := func(reader *gophercloud.ServiceClient, opts limits.ListOpts) []limits.Limit {
		t.Helper()
		// Unbounded typed queries avoid Keystone's repeating truncated-list links.
		pages, err := limits.List(reader, opts).AllPages(t.Context())
		require.NoError(t, err)
		listed, err := limits.ExtractLimits(pages)
		require.NoError(t, err)
		return listed
	}
	assert.ElementsMatch(t, created, list(client, limits.ListOpts{ServiceID: service.ID}))
	assert.Equal(t, []limits.Limit{wantOther}, list(client, limits.ListOpts{
		ServiceID: service.ID, ProjectID: project.ID, ResourceName: "resource_count",
	}))
	assert.Equal(t, []limits.Limit{wantDomain}, list(client, limits.ListOpts{DomainID: domain.ID}))
	model, err := limits.GetEnforcementModel(t.Context(), client).Extract()
	require.NoError(t, err)
	assert.Equal(t, &limits.EnforcementModel{
		Name: "flat", Description: "Limit enforcement and validation does not take project hierarchy into consideration.",
	}, model)
	memberClient := &gophercloud.ServiceClient{ProviderClient: member, Endpoint: client.Endpoint}
	read, err := limits.Get(t.Context(), memberClient, own.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, &wantOwn, read)
	assert.Equal(t, []limits.Limit{wantOwn}, list(memberClient, limits.ListOpts{ServiceID: service.ID}))
	assert.Empty(t, list(memberClient, limits.ListOpts{ServiceID: service.ID, ProjectID: project.ID}))
	assert.Empty(t, list(memberClient, limits.ListOpts{DomainID: domain.ID}))
	for _, id := range []string{other.ID, domainLimit.ID} {
		_, err := limits.Get(t.Context(), memberClient, id).Extract()
		assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)
	}
	_, err = limits.BatchCreate(t.Context(), memberClient, limits.BatchCreateOpts{
		{ServiceID: service.ID, ResourceName: "resource_count", ProjectID: memberProject, ResourceLimit: 2},
	}).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)
	denied := 2
	_, err = limits.Update(t.Context(), memberClient, own.ID, limits.UpdateOpts{ResourceLimit: &denied}).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)
	err = limits.Delete(t.Context(), memberClient, own.ID).ExtractErr()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)
	assert.ElementsMatch(t, created, list(client, limits.ListOpts{ServiceID: service.ID}))

	zero, empty := 0, ""
	updated, err := limits.Update(t.Context(), client, own.ID, limits.UpdateOpts{
		ResourceLimit: &zero, Description: &empty,
	}).Extract()
	require.NoError(t, err)
	assert.Equal(t, &wantOwn, updated, "Keystone ignores falsey PATCH values")
	unlimited, description := -1, "updated%2F+limit"
	updated, err = limits.Update(t.Context(), client, own.ID, limits.UpdateOpts{
		ResourceLimit: &unlimited, Description: &description,
	}).Extract()
	require.NoError(t, err)
	wantOwn.ResourceLimit, wantOwn.Description = unlimited, description
	assert.Equal(t, &wantOwn, updated)
	read, err = limits.Get(t.Context(), memberClient, own.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, &wantOwn, read)
	blockedDescription := "must not change while referenced"
	_, err = registeredlimits.Update(t.Context(), client, registered[0].ID,
		registeredlimits.UpdateOpts{Description: &blockedDescription}).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)
	err = registeredlimits.Delete(t.Context(), client, registered[0].ID).ExtractErr()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)
	registration, err := registeredlimits.Get(t.Context(), client, registered[0].ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, &registered[0], registration)

	atomicRegistration, err := registeredlimits.BatchCreate(t.Context(), client, registeredlimits.BatchCreateOpts{
		{ServiceID: service.ID, ResourceName: "atomic_resource", DefaultLimit: 10},
	}).Extract()
	require.NoError(t, err)
	require.Len(t, atomicRegistration, 1)
	valid := limits.CreateOpts{
		ServiceID: service.ID, ResourceName: "atomic_resource", ProjectID: memberProject, ResourceLimit: 1,
	}
	_, err = limits.BatchCreate(t.Context(), client, limits.BatchCreateOpts{
		valid,
		{ServiceID: service.ID, ResourceName: "unregistered_resource", ProjectID: memberProject, ResourceLimit: 1},
	}).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)
	assert.Empty(t, list(client, limits.ListOpts{ServiceID: service.ID, ResourceName: "atomic_resource"}))
	_, err = limits.BatchCreate(t.Context(), client, limits.BatchCreateOpts{
		valid,
		{ServiceID: service.ID, ResourceName: "resource_count", ProjectID: memberProject, ResourceLimit: 9},
	}).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusConflict), "%v", err)
	assert.Empty(t, list(client, limits.ListOpts{ServiceID: service.ID, ResourceName: "atomic_resource"}))
	assert.ElementsMatch(t, []limits.Limit{wantOwn, wantOther, wantDomain}, list(client, limits.ListOpts{ServiceID: service.ID}))

	for _, limit := range []limits.Limit{wantOwn, wantOther, wantDomain} {
		require.NoError(t, limits.Delete(t.Context(), client, limit.ID).ExtractErr())
		_, err := limits.Get(t.Context(), client, limit.ID).Extract()
		assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
	}
	assert.Empty(t, list(client, limits.ListOpts{ServiceID: service.ID}))
	released := "reference released"
	registration, err = registeredlimits.Update(t.Context(), client, registered[0].ID,
		registeredlimits.UpdateOpts{Description: &released}).Extract()
	require.NoError(t, err)
	wantRegistration := registered[0]
	wantRegistration.Description = released
	assert.Equal(t, &wantRegistration, registration)
	for _, id := range []string{registered[0].ID, atomicRegistration[0].ID} {
		require.NoError(t, registeredlimits.Delete(t.Context(), client, id).ExtractErr())
	}
	require.NoError(t, projects.Delete(t.Context(), client, project.ID).ExtractErr())
	disabled := false
	_, err = domains.Update(t.Context(), client, domain.ID, domains.UpdateOpts{Enabled: &disabled}).Extract()
	require.NoError(t, err)
	require.NoError(t, domains.Delete(t.Context(), client, domain.ID).ExtractErr())
	require.NoError(t, services.Delete(t.Context(), client, service.ID).ExtractErr())
}
