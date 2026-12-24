package server_test

import (
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/loadbalancer/v2/flavorprofiles"
	"github.com/gophercloud/gophercloud/v2/openstack/loadbalancer/v2/flavors"
	"github.com/gophercloud/gophercloud/v2/openstack/loadbalancer/v2/loadbalancers"
	"github.com/gophercloud/gophercloud/v2/openstack/loadbalancer/v2/providers"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGophercloudManagesLoadBalancerFlavors(t *testing.T) {
	instance := startLoadBalancerServer(t)
	subnetID := newLoadBalancerCaller(t, instance).subnet(t)
	client, err := openstack.NewLoadBalancerV2(
		authenticate(t, instance), gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	admin := *client
	admin.ProviderClient = &gophercloud.ProviderClient{TokenID: issueAdminToken(t, instance, "").ID}

	profile, err := flavorprofiles.Create(t.Context(), &admin, flavorprofiles.CreateOpts{
		Name: "single", ProviderName: "amphora", FlavorData: `{"loadbalancer_topology": "SINGLE"}`,
	}).Extract()
	require.NoError(t, err)
	flavor, err := flavors.Create(t.Context(), &admin, flavors.CreateOpts{
		Name: "small", FlavorProfileId: profile.ID, Enabled: true,
	}).Extract()
	require.NoError(t, err)
	updated, err := flavors.Update(t.Context(), &admin, flavor.ID, flavors.UpdateOpts{
		Description: "One amphora", Enabled: true,
	}).Extract()
	require.NoError(t, err)
	pages, err := flavors.List(client, flavors.ListOpts{}).AllPages(t.Context())
	require.NoError(t, err)
	listed, err := flavors.ExtractFlavors(pages)
	require.NoError(t, err)
	pages, err = flavorprofiles.List(&admin, flavorprofiles.ListOpts{}).AllPages(t.Context())
	require.NoError(t, err)
	profiles, err := flavorprofiles.ExtractFlavorProfiles(pages)
	require.NoError(t, err)
	balancer, err := loadbalancers.Create(t.Context(), client, loadbalancers.CreateOpts{
		VipSubnetID: subnetID, FlavorID: flavor.ID,
	}).Extract()
	require.NoError(t, err)

	assert.Equal(t, "One amphora", updated.Description)
	assert.Equal(t, []flavors.Flavor{*updated}, listed)
	assert.Equal(t, []flavorprofiles.FlavorProfile{*profile}, profiles)
	assert.Equal(t, flavor.ID, balancer.FlavorID)
	assert.Equal(t, "amphora", balancer.Provider)

	err = flavors.Delete(t.Context(), client, flavor.ID).ExtractErr()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden))
	err = flavors.Delete(t.Context(), &admin, flavor.ID).ExtractErr()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusConflict))
	require.NoError(t, loadbalancers.Delete(
		t.Context(), client, balancer.ID, loadbalancers.DeleteOpts{}).ExtractErr())
	require.NoError(t, flavors.Delete(t.Context(), &admin, flavor.ID).ExtractErr())
	require.NoError(t, flavorprofiles.Delete(t.Context(), &admin, profile.ID).ExtractErr())
	_, err = flavorprofiles.Get(t.Context(), &admin, profile.ID).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound))
}

func TestGophercloudListsProviderCapabilities(t *testing.T) {
	instance := startLoadBalancerServer(t)
	client, err := openstack.NewLoadBalancerV2(
		authenticate(t, instance), gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	client.ProviderClient = &gophercloud.ProviderClient{TokenID: issueAdminToken(t, instance, "").ID}

	flavorCapabilities, err := providers.ListFlavorCapabilities(
		t.Context(), client, "amphora", providers.ListFlavorCapabilitiesOpts{}).Extract()
	require.NoError(t, err)
	zoneCapabilities, err := providers.ListAvailabilityZoneCapabilities(
		t.Context(), client, "octavia", providers.ListAvailabilityZoneCapabilitiesOpts{}).Extract()
	require.NoError(t, err)
	_, err = providers.ListFlavorCapabilities(
		t.Context(), client, "ovn", providers.ListFlavorCapabilitiesOpts{}).Extract()

	names := []string{}
	for _, capability := range flavorCapabilities {
		names = append(names, capability.Name)
	}
	assert.ElementsMatch(t, []string{
		"loadbalancer_topology", "compute_flavor", "amp_image_tag", "sriov_vip", "allow_member_sriov",
	}, names)
	assert.Contains(t, zoneCapabilities, providers.Capability{
		Name: "compute_zone", Description: "The compute availability zone.",
	})
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusBadRequest))
}
