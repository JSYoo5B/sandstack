package conformance

import (
	"context"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/catalog"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/endpoints"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/regions"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/services"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func identityRegions(t *testing.T, env *Env) {
	identity := env.Admin().Identity()
	member := env.Primary().Identity()
	ctx := env.Ctx()
	parentID := env.Name("region")

	parent, err := regions.Create(ctx, identity, regions.CreateOpts{
		ID: parentID, Description: "conformance region",
	}).Extract()
	require.NoError(t, err)
	env.Cleanup("region "+parentID, func(ctx context.Context) error {
		err := regions.Delete(ctx, identity, parentID).ExtractErr()
		if gophercloud.ResponseCodeIs(err, http.StatusNotFound) {
			return nil
		}
		return err
	})
	assert.Equal(t, "conformance region", parent.Description)
	child, err := regions.Create(ctx, identity, regions.CreateOpts{ParentRegionID: parentID}).Extract()
	require.NoError(t, err)
	env.Alias(child.ID, "child-region")

	read, err := regions.Get(ctx, member, child.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, parentID, read.ParentRegionID)
	pages, err := regions.List(member, regions.ListOpts{ParentRegionID: parentID}).AllPages(ctx)
	require.NoError(t, err)
	children, err := regions.ExtractRegions(pages)
	require.NoError(t, err)
	require.Len(t, children, 1)
	assert.Equal(t, child.ID, children[0].ID)
	description := "renamed"
	updated, err := regions.Update(ctx, identity, child.ID, regions.UpdateOpts{Description: &description}).Extract()
	require.NoError(t, err)
	assert.Equal(t, "renamed", updated.Description)

	_, err = regions.Create(ctx, identity, regions.CreateOpts{ID: parentID}).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusConflict), "%v", err)
	_, err = regions.Create(ctx, identity, regions.CreateOpts{ParentRegionID: env.Name("absent")}).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
	_, err = regions.Update(ctx, identity, parentID, regions.UpdateOpts{ParentRegionID: child.ID}).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusBadRequest), "%v", err)
	_, err = regions.Create(ctx, member, regions.CreateOpts{}).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)

	require.NoError(t, regions.Delete(ctx, identity, parentID).ExtractErr())
	_, err = regions.Get(ctx, member, child.ID).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
}

func identityCatalogAdmin(t *testing.T, env *Env) {
	admin := env.Admin()
	identity := admin.Identity()
	ctx := env.Ctx()
	serviceType := env.Name("service-type")
	regionID := env.Name("endpoint-region")
	disabled := false

	service, err := services.Create(ctx, identity, services.CreateOpts{
		Type: serviceType, Name: env.Name("service"), Description: "conformance service",
	}).Extract()
	require.NoError(t, err)
	env.Alias(service.ID, "service")
	env.Cleanup("service "+service.ID, func(ctx context.Context) error {
		err := services.Delete(ctx, identity, service.ID).ExtractErr()
		if gophercloud.ResponseCodeIs(err, http.StatusNotFound) {
			return nil
		}
		return err
	})
	env.Cleanup("region "+regionID, func(ctx context.Context) error {
		err := regions.Delete(ctx, identity, regionID).ExtractErr()
		if gophercloud.ResponseCodeIs(err, http.StatusNotFound) {
			return nil
		}
		return err
	})
	pages, err := services.List(identity, services.ListOpts{ServiceType: serviceType}).AllPages(ctx)
	require.NoError(t, err)
	listed, err := services.ExtractServices(pages)
	require.NoError(t, err)
	require.Len(t, listed, 1)
	assert.Equal(t, "conformance service", listed[0].Description)

	endpoint, err := endpoints.Create(ctx, identity, endpoints.CreateOpts{
		Availability: gophercloud.AvailabilityPublic, Region: regionID, ServiceID: service.ID,
		URL: "https://conformance.example.test/v1/$(project_id)s",
	}).Extract()
	require.NoError(t, err)
	env.Alias(endpoint.ID, "endpoint")
	assert.Equal(t, regionID, endpoint.RegionID)
	_, err = regions.Get(ctx, identity, regionID).Extract()
	require.NoError(t, err)
	pages, err = endpoints.List(identity, endpoints.ListOpts{ServiceID: service.ID}).AllPages(ctx)
	require.NoError(t, err)
	listedEndpoints, err := endpoints.ExtractEndpoints(pages)
	require.NoError(t, err)
	require.Len(t, listedEndpoints, 1)

	pages, err = catalog.List(identity).AllPages(ctx)
	require.NoError(t, err)
	entries, err := catalog.ExtractServiceCatalog(pages)
	require.NoError(t, err)
	var urls []string
	for _, entry := range entries {
		if entry.ID == service.ID {
			for _, published := range entry.Endpoints {
				urls = append(urls, published.URL)
			}
		}
	}
	assert.Equal(t, []string{"https://conformance.example.test/v1/" + admin.ProjectID()}, urls)

	_, err = endpoints.Update(ctx, identity, endpoint.ID, endpoints.UpdateOpts{Enabled: &disabled}).Extract()
	require.NoError(t, err)
	err = regions.Delete(ctx, identity, regionID).ExtractErr()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)
	_, err = endpoints.Create(ctx, identity, endpoints.CreateOpts{
		Availability: gophercloud.AvailabilityPublic, ServiceID: service.ID,
		URL: "https://conformance.example.test/$(domain_id)s",
	}).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusBadRequest), "%v", err)
	_, err = services.List(env.Primary().Identity(), services.ListOpts{ServiceType: serviceType}).AllPages(ctx)
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)

	require.NoError(t, services.Delete(ctx, identity, service.ID).ExtractErr())
	_, err = endpoints.Get(ctx, identity, endpoint.ID).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
	require.NoError(t, regions.Delete(ctx, identity, regionID).ExtractErr())
}
