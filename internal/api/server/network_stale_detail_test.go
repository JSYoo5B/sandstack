package server_test

import (
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/attributestags"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/networks"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/subnets"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGophercloudObservesStaleNetworkDetailAndCurrentMutations(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	client, err := openstack.NewNetworkV2(provider, gophercloud.EndpointOpts{
		Region: "RegionOne", Availability: gophercloud.AvailabilityPublic,
	})
	require.NoError(t, err)
	ctx := t.Context()
	created, err := networks.Create(ctx, client, networks.CreateOpts{
		Name: "captured-network", AvailabilityZoneHints: []string{"nova"},
	}).Extract()
	require.NoError(t, err)
	firstSubnet, err := subnets.Create(ctx, client, subnets.CreateOpts{
		NetworkID: created.ID, CIDR: "10.80.0.0/24", IPVersion: gophercloud.IPv4,
	}).Extract()
	require.NoError(t, err)
	_, err = attributestags.ReplaceAll(ctx, client, "networks", created.ID,
		attributestags.ReplaceAllOpts{Tags: []string{"red"}}).Extract()
	require.NoError(t, err)
	baseline, err := networks.Get(ctx, client, created.ID).Extract()
	require.NoError(t, err)
	list := func(name string) networks.Network {
		t.Helper()
		pages, err := networks.List(client, networks.ListOpts{Name: name}).AllPages(ctx)
		require.NoError(t, err)
		listed, err := networks.ExtractNetworks(pages)
		require.NoError(t, err)
		require.Len(t, listed, 1)
		return listed[0]
	}
	assert.Equal(t, *baseline, list(baseline.Name))
	detail := networksPath + "/" + created.ID
	auth := map[string]string{"X-Auth-Token": provider.Token()}
	status, _, body := request(t, instance, http.MethodGet, detail, "", auth)
	require.Equal(t, http.StatusOK, status, "%s", body)
	baselineWire := string(body)
	stale := "/_sandstack/network/networks/" + created.ID + "/stale-detail"
	admin := map[string]string{"X-SandStack-Admin-Token": adminToken}
	status, _, body = request(t, instance, http.MethodPut, stale, "", admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	name, enabled := "current-network", false

	updated, err := networks.Update(ctx, client, created.ID, networks.UpdateOpts{
		Name: &name, AdminStateUp: &enabled,
	}).Extract()

	require.NoError(t, err)
	assert.Equal(t, name, updated.Name)
	assert.False(t, updated.AdminStateUp)
	assert.Equal(t, "ACTIVE", updated.Status)
	_, err = attributestags.ReplaceAll(ctx, client, "networks", created.ID,
		attributestags.ReplaceAllOpts{Tags: []string{"blue"}}).Extract()
	require.NoError(t, err)
	secondSubnet, err := subnets.Create(ctx, client, subnets.CreateOpts{
		NetworkID: created.ID, CIDR: "10.81.0.0/24", IPVersion: gophercloud.IPv4,
	}).Extract()
	require.NoError(t, err)
	current := list(name)
	assert.Equal(t, name, current.Name)
	assert.False(t, current.AdminStateUp)
	assert.Equal(t, "ACTIVE", current.Status)
	assert.Equal(t, []string{"blue"}, current.Tags)
	assert.ElementsMatch(t, []string{firstSubnet.ID, secondSubnet.ID}, current.Subnets)
	tags, err := attributestags.List(ctx, client, "networks", created.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, current.Tags, tags)
	for range 2 {
		staleDetail, err := networks.Get(ctx, client, created.ID).Extract()
		require.NoError(t, err)
		assert.Equal(t, baseline, staleDetail)
		status, headers, body := request(t, instance, http.MethodGet, detail, "", auth)
		require.Equal(t, http.StatusOK, status, "%s", body)
		requireJSON(t, headers)
		assert.JSONEq(t, baselineWire, string(body))
		status, _, body = request(t, instance, http.MethodPut, stale, "", admin)
		require.Equal(t, http.StatusNoContent, status, "%s", body)
	}
	for range 2 {
		status, _, body = request(t, instance, http.MethodDelete, stale, "", admin)
		require.Equal(t, http.StatusNoContent, status, "%s", body)
		read, err := networks.Get(ctx, client, created.ID).Extract()
		require.NoError(t, err)
		assert.Equal(t, current, *read)
	}

	status, _, body = request(t, instance, http.MethodPut, stale, "", admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	latestName := "latest-network"
	_, err = networks.Update(ctx, client, created.ID, networks.UpdateOpts{Name: &latestName}).Extract()
	require.NoError(t, err)
	require.NoError(t, attributestags.Add(ctx, client, "networks", created.ID, "green").ExtractErr())
	require.NoError(t, subnets.Delete(ctx, client, secondSubnet.ID).ExtractErr())
	status, _, body = request(t, instance, http.MethodPut,
		"/_sandstack/network/networks/"+created.ID+"/unavailable-detail", "", admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)

	_, err = networks.Get(ctx, client, created.ID).Extract()

	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusServiceUnavailable), "%v", err)
	retried, err := networks.Get(ctx, client, created.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, current, *retried)
	latest := list(latestName)
	assert.Equal(t, []string{"blue", "green"}, latest.Tags)
	assert.Equal(t, []string{firstSubnet.ID}, latest.Subnets)
	status, _, body = request(t, instance, http.MethodDelete, stale, "", admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	read, err := networks.Get(ctx, client, created.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, latest, *read)
}

func TestNetworkStaleDetailControlsAndReset(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	provider := authenticate(t, instance)
	second := authenticateSecond(t, instance)
	auth := map[string]string{"X-Auth-Token": provider.Token()}
	admin := map[string]string{"X-SandStack-Admin-Token": adminToken}
	wrongAdmin := map[string]string{"X-SandStack-Admin-Token": provider.Token()}
	detail := networksPath + "/" + fixtureNetworkID
	stale := "/_sandstack/network/networks/" + fixtureNetworkID + "/stale-detail"
	status, _, body := request(t, instance, http.MethodGet, detail, "", auth)
	require.Equal(t, http.StatusOK, status, "%s", body)
	baseline := string(body)
	status, _, body = request(t, instance, http.MethodPut, stale, "", wrongAdmin)
	require.Equal(t, http.StatusUnauthorized, status, "%s", body)
	status, _, body = request(t, instance, http.MethodPut, stale, "", admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	status, _, body = request(t, instance, http.MethodPut, detail, `{"network":{"name":"current"}}`, auth)
	require.Equal(t, http.StatusOK, status, "%s", body)
	status, _, body = request(t, instance, http.MethodDelete, stale, "", wrongAdmin)
	require.Equal(t, http.StatusUnauthorized, status, "%s", body)
	for _, rejected := range []struct {
		path   string
		token  string
		status int
	}{
		{detail, "invalid-token", http.StatusUnauthorized},
		{detail, second.Token(), http.StatusNotFound},
		{detail + "?fields=id", provider.Token(), http.StatusBadRequest},
		{networksPath + "/" + missingNetworkMarker, provider.Token(), http.StatusNotFound},
	} {
		status, _, body := request(t, instance, http.MethodGet, rejected.path, "",
			map[string]string{"X-Auth-Token": rejected.token})
		assert.Equal(t, rejected.status, status, "%s", body)
	}
	missingControl := "/_sandstack/network/networks/" + missingNetworkMarker + "/stale-detail"
	for _, method := range []string{http.MethodPut, http.MethodDelete} {
		status, _, body = request(t, instance, method, missingControl, "", admin)
		assert.Equal(t, http.StatusNotFound, status, "%s: %s", method, body)
	}
	status, _, body = request(t, instance, http.MethodGet, detail, "", auth)
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.JSONEq(t, baseline, string(body))

	status, _, body = request(t, instance, http.MethodPost, "/_sandstack/reset", "", admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	status, _, body = request(t, instance, http.MethodGet, detail, "", auth)
	require.Equal(t, http.StatusUnauthorized, status, "%s", body)
	auth["X-Auth-Token"] = authenticate(t, instance).Token()
	status, _, body = request(t, instance, http.MethodPut, detail, `{"network":{"name":"after-reset"}}`, auth)
	require.Equal(t, http.StatusOK, status, "%s", body)
	updated := string(body)
	status, _, body = request(t, instance, http.MethodGet, detail, "", auth)
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.JSONEq(t, updated, string(body))
}
