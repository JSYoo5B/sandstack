package server_test

import (
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/regions"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/registeredlimits"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/services"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGophercloudManagesRegisteredLimitsWithCatalogReferences(t *testing.T) {
	instance := startServer(t, "")
	client := domainAdminClient(t, instance, false)
	service, err := services.Create(t.Context(), client, services.CreateOpts{
		Type: "registered-limit-test", Name: "registered limit service", Description: "owned prerequisite",
	}).Extract()
	require.NoError(t, err)
	region, err := regions.Create(t.Context(), client, regions.CreateOpts{
		ID: "registered-limits-region", Description: "owned registered limit region",
	}).Extract()
	require.NoError(t, err)
	created, err := registeredlimits.BatchCreate(t.Context(), client, registeredlimits.BatchCreateOpts{
		{
			ServiceID: service.ID, RegionID: region.ID, ResourceName: "regional_resource",
			DefaultLimit: 10, Description: "regional%2F+한도",
		},
		{ServiceID: service.ID, ResourceName: "global_resource", DefaultLimit: 20},
	}).Extract()
	require.NoError(t, err)
	require.Len(t, created, 2)
	var regional, global registeredlimits.RegisteredLimit
	for _, limit := range created {
		require.Regexp(t, keystoneID, limit.ID)
		if limit.ResourceName == "regional_resource" {
			regional = limit
		} else {
			global = limit
		}
	}
	require.NotEmpty(t, regional.ID)
	require.NotEmpty(t, global.ID)
	assert.NotEqual(t, regional.ID, global.ID)
	wantRegional := registeredlimits.RegisteredLimit{
		ID: regional.ID, ServiceID: service.ID, RegionID: region.ID,
		ResourceName: "regional_resource", DefaultLimit: 10, Description: "regional%2F+한도",
		Links: map[string]any{"self": client.ServiceURL("registered_limits", regional.ID)},
	}
	wantGlobal := registeredlimits.RegisteredLimit{
		ID: global.ID, ServiceID: service.ID, ResourceName: "global_resource", DefaultLimit: 20,
		Links: map[string]any{"self": client.ServiceURL("registered_limits", global.ID)},
	}
	assert.ElementsMatch(t, []registeredlimits.RegisteredLimit{wantRegional, wantGlobal}, created)
	list := func(reader *gophercloud.ServiceClient, opts registeredlimits.ListOpts) []registeredlimits.RegisteredLimit {
		t.Helper()
		pages, err := registeredlimits.List(reader, opts).AllPages(t.Context())
		require.NoError(t, err)
		limits, err := registeredlimits.ExtractRegisteredLimits(pages)
		require.NoError(t, err)
		return limits
	}
	assert.ElementsMatch(t, created, list(client, registeredlimits.ListOpts{ServiceID: service.ID}))
	assert.Equal(t, []registeredlimits.RegisteredLimit{wantRegional}, list(client, registeredlimits.ListOpts{
		ServiceID: service.ID, RegionID: region.ID, ResourceName: "regional_resource",
	}))
	read, err := registeredlimits.Get(t.Context(), client, regional.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, &wantRegional, read)
	member := &gophercloud.ServiceClient{ProviderClient: authenticate(t, instance), Endpoint: client.Endpoint}
	assert.ElementsMatch(t, created, list(member, registeredlimits.ListOpts{ServiceID: service.ID}))
	read, err = registeredlimits.Get(t.Context(), member, regional.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, &wantRegional, read)
	_, err = registeredlimits.BatchCreate(t.Context(), member, registeredlimits.BatchCreateOpts{
		{ServiceID: service.ID, ResourceName: "unauthorized_resource", DefaultLimit: 5},
	}).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)
	deniedLimit := 5
	_, err = registeredlimits.Update(t.Context(), member, regional.ID,
		registeredlimits.UpdateOpts{DefaultLimit: &deniedLimit}).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)
	err = registeredlimits.Delete(t.Context(), member, global.ID).ExtractErr()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)
	assert.ElementsMatch(t, created, list(client, registeredlimits.ListOpts{ServiceID: service.ID}))

	zero, empty := 0, ""
	updated, err := registeredlimits.Update(t.Context(), client, regional.ID, registeredlimits.UpdateOpts{
		DefaultLimit: &zero, Description: &empty,
	}).Extract()
	require.NoError(t, err)
	wantRegional.DefaultLimit, wantRegional.Description = 0, ""
	assert.Equal(t, &wantRegional, updated)
	_, err = registeredlimits.Update(t.Context(), client, regional.ID,
		registeredlimits.UpdateOpts{ServiceID: service.ID}).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusConflict), "%v", err)
	read, err = registeredlimits.Get(t.Context(), client, regional.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, &wantRegional, read)
	movedService, err := services.Create(t.Context(), client, services.CreateOpts{
		Type: "registered-limit-moved", Name: "relocated registered limit service",
	}).Extract()
	require.NoError(t, err)
	movedRegion, err := regions.Create(t.Context(), client, regions.CreateOpts{
		ID: "registered-limits-moved-region", Description: "relocated limit region",
	}).Extract()
	require.NoError(t, err)
	unlimited, description := -1, "moved%2F+한도"
	updated, err = registeredlimits.Update(t.Context(), client, regional.ID, registeredlimits.UpdateOpts{
		ServiceID: movedService.ID, RegionID: movedRegion.ID, ResourceName: "moved_resource",
		DefaultLimit: &unlimited, Description: &description,
	}).Extract()
	require.NoError(t, err)
	wantRegional.ServiceID, wantRegional.RegionID = movedService.ID, movedRegion.ID
	wantRegional.ResourceName, wantRegional.DefaultLimit, wantRegional.Description = "moved_resource", -1, description
	assert.Equal(t, &wantRegional, updated)
	assert.Equal(t, []registeredlimits.RegisteredLimit{wantGlobal}, list(client, registeredlimits.ListOpts{ServiceID: service.ID}))
	assert.Empty(t, list(client, registeredlimits.ListOpts{RegionID: region.ID}))
	assert.Equal(t, []registeredlimits.RegisteredLimit{wantRegional}, list(member, registeredlimits.ListOpts{
		ServiceID: movedService.ID, RegionID: movedRegion.ID, ResourceName: "moved_resource",
	}))
	_, err = registeredlimits.BatchCreate(t.Context(), client, registeredlimits.BatchCreateOpts{
		{ServiceID: service.ID, ResourceName: "must_rollback", DefaultLimit: 7},
		{
			ServiceID: movedService.ID, RegionID: movedRegion.ID,
			ResourceName: "moved_resource", DefaultLimit: 50,
		},
	}).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusConflict), "%v", err)
	assert.Empty(t, list(client, registeredlimits.ListOpts{ResourceName: "must_rollback"}))
	assert.Equal(t, []registeredlimits.RegisteredLimit{wantGlobal}, list(client, registeredlimits.ListOpts{ServiceID: service.ID}))
	read, err = registeredlimits.Get(t.Context(), member, regional.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, &wantRegional, read)

	for _, limit := range []registeredlimits.RegisteredLimit{wantRegional, wantGlobal} {
		require.NoError(t, registeredlimits.Delete(t.Context(), client, limit.ID).ExtractErr())
		_, err := registeredlimits.Get(t.Context(), member, limit.ID).Extract()
		assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
	}
	assert.Empty(t, list(client, registeredlimits.ListOpts{ServiceID: service.ID}))
	assert.Empty(t, list(client, registeredlimits.ListOpts{ServiceID: movedService.ID}))
	for _, id := range []string{service.ID, movedService.ID} {
		require.NoError(t, services.Delete(t.Context(), client, id).ExtractErr())
		_, err := services.Get(t.Context(), client, id).Extract()
		assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
	}
	for _, id := range []string{region.ID, movedRegion.ID} {
		require.NoError(t, regions.Delete(t.Context(), client, id).ExtractErr())
		_, err := regions.Get(t.Context(), client, id).Extract()
		assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
	}
}
