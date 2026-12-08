package conformance

import (
	"context"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/limits"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/registeredlimits"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/services"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The default flat model and SQL update semantics are source-backed at:
// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/limit/backends/sql.py
func identityLimits(t *testing.T, env *Env) {
	admin := env.Admin().Identity()
	member := env.Primary().Identity()
	ctx := env.Ctx()
	domain := env.AdminDomain("limits")

	model, err := limits.GetEnforcementModel(ctx, member).Extract()
	require.NoError(t, err)
	assert.Equal(t, &limits.EnforcementModel{
		Name: "flat", Description: "Limit enforcement and validation does not take project hierarchy into consideration.",
	}, model)

	service, err := services.Create(ctx, admin, services.CreateOpts{
		Type: env.Name("limit-service"), Name: env.Name("limit-service"),
	}).Extract()
	require.NoError(t, err)
	env.Alias(service.ID, "limit-service")
	env.Cleanup("limit service", func(ctx context.Context) error {
		return services.Delete(ctx, admin, service.ID).ExtractErr()
	})
	resource := env.Name("limit-resource")
	registered, err := registeredlimits.BatchCreate(ctx, admin, registeredlimits.BatchCreateOpts{
		{ServiceID: service.ID, ResourceName: resource, DefaultLimit: 10},
	}).Extract()
	require.NoError(t, err)
	require.Len(t, registered, 1)
	registration := registered[0]
	env.Alias(registration.ID, "limit-registration")
	env.Cleanup("limit registration", func(ctx context.Context) error {
		return registeredlimits.Delete(ctx, admin, registration.ID).ExtractErr()
	})

	createdResult := limits.BatchCreate(ctx, admin, limits.BatchCreateOpts{
		{
			ProjectID: env.Primary().ProjectID(), ServiceID: service.ID, ResourceName: resource,
			ResourceLimit: 25, Description: "project override",
		},
		{DomainID: domain.ID, ServiceID: service.ID, ResourceName: resource, ResourceLimit: 100},
	})
	created, err := createdResult.Extract()
	require.NoError(t, err)
	for _, record := range created {
		id := record.ID
		env.Cleanup("limit "+id, func(ctx context.Context) error {
			return limits.Delete(ctx, admin, id).ExtractErr()
		})
	}
	require.Len(t, created, 2)
	var projectLimit, domainLimit limits.Limit
	for _, record := range created {
		assert.Equal(t, service.ID, record.ServiceID)
		assert.Equal(t, resource, record.ResourceName)
		assert.Equal(t, admin.ServiceURL("limits", record.ID), record.Links["self"])
		if record.ProjectID != "" {
			projectLimit = record
		} else {
			domainLimit = record
		}
	}
	require.NotEmpty(t, projectLimit.ID)
	require.NotEmpty(t, domainLimit.ID)
	env.Alias(projectLimit.ID, "project-limit")
	env.Alias(domainLimit.ID, "domain-limit")
	assert.Equal(t, env.Primary().ProjectID(), projectLimit.ProjectID)
	assert.Equal(t, 25, projectLimit.ResourceLimit)
	assert.Equal(t, domain.ID, domainLimit.DomainID)
	assert.Equal(t, 100, domainLimit.ResourceLimit)
	var createBody map[string]any
	require.NoError(t, createdResult.ExtractInto(&createBody))
	assert.NotContains(t, createBody, "links")

	list := func(client *gophercloud.ServiceClient, opts limits.ListOpts) []limits.Limit {
		t.Helper()
		pages, err := limits.List(client, opts).AllPages(ctx)
		require.NoError(t, err)
		found, err := limits.ExtractLimits(pages)
		require.NoError(t, err)
		return found
	}
	assert.ElementsMatch(t, created, list(admin, limits.ListOpts{ServiceID: service.ID}))
	assert.Equal(t, []limits.Limit{projectLimit}, list(member, limits.ListOpts{ServiceID: service.ID}))
	assert.Equal(t, []limits.Limit{domainLimit}, list(admin, limits.ListOpts{
		ServiceID: service.ID, DomainID: domain.ID,
	}))
	assert.Empty(t, list(member, limits.ListOpts{ServiceID: service.ID, DomainID: domain.ID}))
	read, err := limits.Get(ctx, member, projectLimit.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, &projectLimit, read)
	_, err = limits.Get(ctx, member, domainLimit.ID).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)
	read, err = limits.Get(ctx, admin, domainLimit.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, &domainLimit, read)

	amount, description := 50, "updated override"
	updated, err := limits.Update(ctx, admin, projectLimit.ID, limits.UpdateOpts{
		ResourceLimit: &amount, Description: &description,
	}).Extract()
	require.NoError(t, err)
	projectLimit.ResourceLimit, projectLimit.Description = amount, description
	assert.Equal(t, &projectLimit, updated)
	// The pinned SQL backend ignores false-valued updates, including zero.
	zero, empty := 0, ""
	unchanged, err := limits.Update(ctx, admin, projectLimit.ID, limits.UpdateOpts{
		ResourceLimit: &zero, Description: &empty,
	}).Extract()
	require.NoError(t, err)
	assert.Equal(t, &projectLimit, unchanged)
	unlimited := -1
	updated, err = limits.Update(ctx, admin, projectLimit.ID, limits.UpdateOpts{ResourceLimit: &unlimited}).Extract()
	require.NoError(t, err)
	projectLimit.ResourceLimit = unlimited
	assert.Equal(t, &projectLimit, updated)

	_, err = limits.BatchCreate(ctx, admin, limits.BatchCreateOpts{
		{ProjectID: env.Primary().ProjectID(), ServiceID: service.ID, ResourceName: resource, ResourceLimit: 1},
	}).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusConflict), "%v", err)
	_, err = limits.BatchCreate(ctx, admin, limits.BatchCreateOpts{
		{ProjectID: env.Primary().ProjectID(), ServiceID: service.ID, ResourceName: env.Name("unregistered"), ResourceLimit: 1},
	}).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)
	_, err = limits.Update(ctx, member, projectLimit.ID, limits.UpdateOpts{ResourceLimit: &amount}).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)
	err = limits.Delete(ctx, member, projectLimit.ID).ExtractErr()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)
	_, err = registeredlimits.Update(ctx, admin, registration.ID, registeredlimits.UpdateOpts{Description: &description}).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)
	err = registeredlimits.Delete(ctx, admin, registration.ID).ExtractErr()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)
	assert.ElementsMatch(t, []limits.Limit{projectLimit, domainLimit}, list(admin, limits.ListOpts{ServiceID: service.ID}))

	for _, record := range []limits.Limit{projectLimit, domainLimit} {
		require.NoError(t, limits.Delete(ctx, admin, record.ID).ExtractErr())
		_, err := limits.Get(ctx, admin, record.ID).Extract()
		assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
	}
	assert.Empty(t, list(admin, limits.ListOpts{ServiceID: service.ID}))
	require.NoError(t, registeredlimits.Delete(ctx, admin, registration.ID).ExtractErr())
}
