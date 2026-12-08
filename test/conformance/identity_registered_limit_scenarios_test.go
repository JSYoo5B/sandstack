package conformance

import (
	"context"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/regions"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/registeredlimits"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/services"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func identityRegisteredLimits(t *testing.T, env *Env) {
	identity := env.Admin().Identity()
	member := env.Primary().Identity()
	ctx := env.Ctx()

	service, err := services.Create(ctx, identity, services.CreateOpts{
		Type: env.Name("registered-limit-service"), Name: env.Name("registered-limit-service"),
	}).Extract()
	require.NoError(t, err)
	env.Alias(service.ID, "registered-limit-service")
	env.Cleanup("registered limit service", func(ctx context.Context) error {
		return services.Delete(ctx, identity, service.ID).ExtractErr()
	})
	region, err := regions.Create(ctx, identity, regions.CreateOpts{
		ID: env.Name("registered-limit-region"),
	}).Extract()
	require.NoError(t, err)
	env.Cleanup("registered limit region", func(ctx context.Context) error {
		return regions.Delete(ctx, identity, region.ID).ExtractErr()
	})

	resource := env.Name("registered-limit-resource")
	createdResult := registeredlimits.BatchCreate(ctx, identity, registeredlimits.BatchCreateOpts{
		{ServiceID: service.ID, ResourceName: resource, DefaultLimit: 10},
		{
			ServiceID: service.ID, RegionID: region.ID, ResourceName: resource,
			DefaultLimit: 20, Description: "regional resource limit",
		},
	})
	created, err := createdResult.Extract()
	require.NoError(t, err)
	for _, limit := range created {
		id := limit.ID
		env.Cleanup("registered limit "+id, func(ctx context.Context) error {
			return registeredlimits.Delete(ctx, identity, id).ExtractErr()
		})
	}
	require.Len(t, created, 2)
	var global, regional registeredlimits.RegisteredLimit
	for _, limit := range created {
		if limit.RegionID == "" {
			global = limit
		} else {
			regional = limit
		}
		assert.Equal(t, service.ID, limit.ServiceID)
		assert.Equal(t, resource, limit.ResourceName)
		assert.Equal(t, identity.ServiceURL("registered_limits", limit.ID), limit.Links["self"])
	}
	require.NotEmpty(t, global.ID)
	require.NotEmpty(t, regional.ID)
	env.Alias(global.ID, "global-registered-limit")
	env.Alias(regional.ID, "regional-registered-limit")
	assert.Equal(t, 10, global.DefaultLimit)
	assert.Equal(t, region.ID, regional.RegionID)
	assert.Equal(t, "regional resource limit", regional.Description)
	var createBody map[string]any
	require.NoError(t, createdResult.ExtractInto(&createBody))
	assert.NotContains(t, createBody, "links")

	for _, client := range []*gophercloud.ServiceClient{identity, member} {
		pages, err := registeredlimits.List(client, registeredlimits.ListOpts{
			ServiceID: service.ID,
		}).AllPages(ctx)
		require.NoError(t, err)
		listed, err := registeredlimits.ExtractRegisteredLimits(pages)
		require.NoError(t, err)
		ids := make([]string, 0, len(listed))
		for _, limit := range listed {
			ids = append(ids, limit.ID)
		}
		assert.ElementsMatch(t, []string{global.ID, regional.ID}, ids)

		pages, err = registeredlimits.List(client, registeredlimits.ListOpts{
			ServiceID: service.ID, ResourceName: resource, RegionID: region.ID,
		}).AllPages(ctx)
		require.NoError(t, err)
		listed, err = registeredlimits.ExtractRegisteredLimits(pages)
		require.NoError(t, err)
		require.Len(t, listed, 1)
		assert.Equal(t, regional.ID, listed[0].ID)

		readResult := registeredlimits.Get(ctx, client, global.ID)
		read, err := readResult.Extract()
		require.NoError(t, err)
		assert.Equal(t, global, *read)
		var body struct {
			RegisteredLimit map[string]any `json:"registered_limit"`
		}
		require.NoError(t, readResult.ExtractInto(&body))
		assert.Contains(t, body.RegisteredLimit, "region_id")
		assert.Nil(t, body.RegisteredLimit["region_id"])
		assert.Contains(t, body.RegisteredLimit, "description")
		assert.Nil(t, body.RegisteredLimit["description"])
	}

	defaultLimit := 0
	updated, err := registeredlimits.Update(ctx, identity, global.ID, registeredlimits.UpdateOpts{
		DefaultLimit: &defaultLimit,
	}).Extract()
	require.NoError(t, err)
	assert.Zero(t, updated.DefaultLimit)
	description := "updated resource limit"
	updated, err = registeredlimits.Update(ctx, identity, global.ID, registeredlimits.UpdateOpts{
		Description: &description,
	}).Extract()
	require.NoError(t, err)
	assert.Equal(t, description, updated.Description)
	assert.Zero(t, updated.DefaultLimit)
	unchanged, err := registeredlimits.Update(ctx, identity, global.ID, registeredlimits.UpdateOpts{}).Extract()
	require.NoError(t, err)
	assert.Equal(t, *updated, *unchanged)

	for _, opts := range []registeredlimits.UpdateOpts{
		{ServiceID: service.ID}, {ResourceName: resource}, {RegionID: region.ID},
	} {
		_, err := registeredlimits.Update(ctx, identity, regional.ID, opts).Extract()
		assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusConflict), "%v", err)
	}

	var cleared struct {
		RegisteredLimit map[string]any `json:"registered_limit"`
	}
	_, err = identity.Patch(ctx, identity.ServiceURL("registered_limits", regional.ID), map[string]any{
		"registered_limit": map[string]any{"description": nil},
	}, &cleared, nil)
	require.NoError(t, err)
	assert.Contains(t, cleared.RegisteredLimit, "description")
	assert.Nil(t, cleared.RegisteredLimit["description"])
	_, err = identity.Patch(ctx, identity.ServiceURL("registered_limits", global.ID), map[string]any{
		"registered_limit": map[string]any{"region_id": nil},
	}, nil, nil)
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusConflict), "%v", err)
	_, err = identity.Patch(ctx, identity.ServiceURL("registered_limits", regional.ID), map[string]any{
		"registered_limit": map[string]any{
			"region_id": nil, "resource_name": env.Name("moved-limit-resource"),
		},
	}, &cleared, nil)
	require.NoError(t, err)
	assert.Contains(t, cleared.RegisteredLimit, "region_id")
	assert.Nil(t, cleared.RegisteredLimit["region_id"])
	assert.Equal(t, env.Name("moved-limit-resource"), cleared.RegisteredLimit["resource_name"])

	_, err = registeredlimits.BatchCreate(ctx, identity, registeredlimits.BatchCreateOpts{
		{ServiceID: service.ID, ResourceName: resource, DefaultLimit: 30},
	}).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusConflict), "%v", err)
	_, err = registeredlimits.BatchCreate(ctx, member, registeredlimits.BatchCreateOpts{
		{ServiceID: service.ID, ResourceName: env.Name("member-limit"), DefaultLimit: 1},
	}).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)
	_, err = registeredlimits.Update(ctx, member, global.ID, registeredlimits.UpdateOpts{
		DefaultLimit: &defaultLimit,
	}).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)
	err = registeredlimits.Delete(ctx, member, global.ID).ExtractErr()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)

	for _, id := range []string{global.ID, regional.ID} {
		require.NoError(t, registeredlimits.Delete(ctx, identity, id).ExtractErr())
		_, err = registeredlimits.Get(ctx, member, id).Extract()
		assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
	}
	pages, err := registeredlimits.List(member, registeredlimits.ListOpts{ServiceID: service.ID}).AllPages(ctx)
	require.NoError(t, err)
	remaining, err := registeredlimits.ExtractRegisteredLimits(pages)
	require.NoError(t, err)
	assert.Empty(t, remaining)
}
