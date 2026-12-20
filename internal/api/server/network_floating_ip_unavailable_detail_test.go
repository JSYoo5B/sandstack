package server_test

import (
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/attributestags"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/layer3/floatingips"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGophercloudRetriesFloatingIPDetailAfterTransientFailure(t *testing.T) {
	instance := startServer(t, "")
	resources := createFloatingIPResources(t, authenticate(t, instance))
	clients := newBootClients(t, instance)
	ctx := t.Context()
	server, err := servers.Create(ctx, clients.compute, servers.CreateOpts{
		Name: "floating-detail-reader", ImageRef: fixtureImageID, FlavorRef: "1",
		Networks: []servers.Network{{Port: resources.portID}},
	}, nil).Extract()
	require.NoError(t, err)
	waitForServer(t, clients.compute, server.ID, "ACTIVE")
	created, err := floatingips.Create(ctx, clients.network, floatingips.CreateOpts{
		FloatingNetworkID: resources.externalNetworkID, Description: "preserved",
	}).Extract()
	require.NoError(t, err)
	baseline, err := floatingips.Get(ctx, clients.network, created.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, "DOWN", baseline.Status)
	assert.Empty(t, baseline.PortID)
	control := "/_sandstack/network/floatingips/" + created.ID + "/unavailable-detail"
	admin := map[string]string{"X-SandStack-Admin-Token": adminToken}
	for range 2 {
		status, _, body := request(t, instance, http.MethodPut, control, "", admin)
		require.Equal(t, http.StatusNoContent, status, "%s", body)
		assert.Empty(t, body)
	}

	updated, err := floatingips.Update(ctx, clients.network, created.ID,
		floatingips.UpdateOpts{PortID: &resources.portID}).Extract()
	require.NoError(t, err)
	assert.Equal(t, resources.portID, updated.PortID)
	assert.Equal(t, resources.fixedIP, updated.FixedIP)
	assert.Equal(t, baseline.FloatingIP, updated.FloatingIP)
	assert.Equal(t, baseline.Description, updated.Description)
	pages, err := floatingips.List(clients.network, floatingips.ListOpts{PortID: resources.portID}).AllPages(ctx)
	require.NoError(t, err)
	listed, err := floatingips.ExtractFloatingIPs(pages)
	require.NoError(t, err)
	expected := *updated
	expected.Status = "ACTIVE"
	assert.Equal(t, withoutRevisionState([]floatingips.FloatingIP{expected}), withoutRevisionState(listed))
	tags, err := attributestags.List(ctx, clients.network, "floatingips", created.ID).Extract()
	require.NoError(t, err)
	assert.Empty(t, tags)
	addressesPage, err := servers.ListAddresses(clients.compute, server.ID).AllPages(ctx)
	require.NoError(t, err)
	addresses, err := servers.ExtractAddresses(addressesPage)
	require.NoError(t, err)
	assert.Equal(t, map[string][]servers.Address{"router-network": {
		{Version: 4, Address: resources.fixedIP}, {Version: 4, Address: created.FloatingIP},
	}}, addresses)

	_, err = floatingips.Get(ctx, clients.network, created.ID).Extract()

	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusServiceUnavailable), "%v", err)
	recovered, err := floatingips.Get(ctx, clients.network, created.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, withoutRevisionState(&expected), withoutRevisionState(recovered))
	repeated, err := floatingips.Get(ctx, clients.network, created.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, recovered, repeated)
}

// The transient control is SandStack-specific; the error uses Neutron's fault envelope.
// https://github.com/openstack/neutron/blob/ba6e6096ce38b124d8afbfb347dd35e4e31ffd3f/neutron/api/api_common.py#L524-L536
// https://github.com/openstack/neutron/blob/ba6e6096ce38b124d8afbfb347dd35e4e31ffd3f/neutron/db/l3_db.py#L1256-L1283
// https://github.com/openstack/neutron/blob/ba6e6096ce38b124d8afbfb347dd35e4e31ffd3f/neutron/db/l3_db.py#L1782-L1784
func TestNeutronFloatingIPTransientDetailWireAndControls(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	provider, second := authenticate(t, instance), authenticateSecond(t, instance)
	resources := createFloatingIPResources(t, provider)
	ctx := t.Context()
	created, err := floatingips.Create(ctx, resources.service, floatingips.CreateOpts{
		FloatingNetworkID: resources.externalNetworkID,
	}).Extract()
	require.NoError(t, err)
	admin := map[string]string{"X-SandStack-Admin-Token": adminToken}
	auth := map[string]string{"X-Auth-Token": provider.Token()}
	control := "/_sandstack/network/floatingips/" + created.ID + "/unavailable-detail"
	detail := floatingIPsPath + "/" + created.ID
	status, _, baseline := request(t, instance, http.MethodGet, detail, "", auth)
	require.Equal(t, http.StatusOK, status, "%s", baseline)
	for _, method := range []string{http.MethodPut, http.MethodDelete} {
		for _, headers := range []map[string]string{nil, {"X-SandStack-Admin-Token": provider.Token()}} {
			status, _, body := request(t, instance, method, control, "", headers)
			assert.Equal(t, http.StatusUnauthorized, status, "%s", body)
		}
		status, _, body := request(t, instance, method,
			"/_sandstack/network/floatingips/"+missingNetworkMarker+"/unavailable-detail", "", admin)
		assert.Equal(t, http.StatusNotFound, status, "%s", body)
	}
	status, _, body := request(t, instance, http.MethodPut, control, "", admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	assert.Empty(t, body)
	unscoped, _ := newUnscopedIdentityClient(t, instance.URL+identityPath)
	for _, rejected := range []struct {
		path, token string
		status      int
	}{
		{detail, "", http.StatusUnauthorized},
		{detail, "invalid-token", http.StatusUnauthorized},
		{detail, second.Token(), http.StatusNotFound},
		{detail, unscoped.Token(), http.StatusForbidden},
		{detail + "?description=x", provider.Token(), http.StatusBadRequest},
		{floatingIPsPath + "/" + missingNetworkMarker, provider.Token(), http.StatusNotFound},
	} {
		status, _, body := request(t, instance, http.MethodGet, rejected.path, "",
			map[string]string{"X-Auth-Token": rejected.token})
		assert.Equal(t, rejected.status, status, "%s", body)
	}

	status, headers, body := request(t, instance, http.MethodGet, detail, "", auth)

	require.Equal(t, http.StatusServiceUnavailable, status, "%s", body)
	requireJSON(t, headers)
	assert.JSONEq(t, `{"NeutronError":{"type":"HTTPServiceUnavailable","message":"Floating IP details are temporarily unavailable.","detail":""}}`, string(body))
	assert.Equal(t, "no-store", headers.Get("Cache-Control"))
	assert.Empty(t, headers.Get("Retry-After"))
	status, _, body = request(t, instance, http.MethodGet, detail, "", auth)
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.JSONEq(t, string(baseline), string(body))
	status, _, body = request(t, instance, http.MethodPut, control, "", admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	for range 2 {
		status, _, body = request(t, instance, http.MethodDelete, control, "", admin)
		require.Equal(t, http.StatusNoContent, status, "%s", body)
		assert.Empty(t, body)
	}
	_, err = floatingips.Get(ctx, resources.service, created.ID).Extract()
	require.NoError(t, err)
	status, _, body = request(t, instance, http.MethodPut, control, "", admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	require.NoError(t, floatingips.Delete(ctx, resources.service, created.ID).ExtractErr())
	status, _, body = request(t, instance, http.MethodDelete, control, "", admin)
	assert.Equal(t, http.StatusNotFound, status, "%s", body)

	resetIP, err := floatingips.Create(ctx, resources.service, floatingips.CreateOpts{
		FloatingNetworkID: resources.externalNetworkID,
	}).Extract()
	require.NoError(t, err)
	resetControl := "/_sandstack/network/floatingips/" + resetIP.ID + "/unavailable-detail"
	status, _, body = request(t, instance, http.MethodPut, resetControl, "", admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	status, _, body = request(t, instance, http.MethodPost, "/_sandstack/reset", "", admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	status, _, body = request(t, instance, http.MethodDelete, resetControl, "", admin)
	assert.Equal(t, http.StatusNotFound, status, "%s", body)
}
