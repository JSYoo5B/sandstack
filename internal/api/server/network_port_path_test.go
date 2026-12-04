package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/networks"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/ports"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://www.rfc-editor.org/rfc/rfc3986#section-2.3
// https://github.com/openstack/neutron/blob/1f87c5161e006615cdfb487e385db0e1e693d1f8/neutron/db/ipam_pluggable_backend.py#L366-L419
// https://github.com/openstack/neutron/blob/1f87c5161e006615cdfb487e385db0e1e693d1f8/neutron/db/ipam_pluggable_backend.py#L519-L529
func TestGophercloudUsesEncodedPortPathsAndReleasesAddresses(t *testing.T) {
	instance := startServer(t, "")
	resources := createRouterInterfaceResources(t, authenticate(t, instance))
	client, ctx := resources.service, t.Context()
	address := func(ip string) []ports.IP {
		return []ports.IP{{SubnetID: resources.subnetID, IPAddress: ip}}
	}
	create := func(ip string) *ports.Port {
		t.Helper()
		port, err := ports.Create(ctx, client, ports.CreateOpts{
			NetworkID: resources.networkID, FixedIPs: address(ip),
		}).Extract()
		require.NoError(t, err)
		return port
	}
	original := create("10.66.0.2")
	encoded := strings.Replace(original.ID, "-", "%2D", 1)
	read, err := ports.Get(ctx, client, encoded).Extract()
	require.NoError(t, err)
	assert.Equal(t, original, read)
	admin := map[string]string{"X-SandStack-Admin-Token": adminToken}
	status, _, body := request(t, instance, http.MethodPut,
		"/_sandstack/network/networks/"+resources.networkID+"/unavailable-detail", "", admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)

	name := "port%2Dname"
	renamed, err := ports.Update(ctx, client, encoded, ports.UpdateOpts{Name: &name}).Extract()
	require.NoError(t, err)
	want := *original
	want.Name = name
	assert.Equal(t, withoutRevisionState(&want), withoutRevisionState(renamed))
	updated, err := ports.Update(ctx, client, encoded, ports.UpdateOpts{FixedIPs: address("10.66.0.50")}).Extract()
	require.NoError(t, err)
	want.FixedIPs = address("10.66.0.50")
	assert.Equal(t, withoutRevisionState(&want), withoutRevisionState(updated))
	current, err := ports.Get(ctx, client, original.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, updated, current)
	pages, err := ports.List(client, ports.ListOpts{ID: original.ID}).AllPages(ctx)
	require.NoError(t, err)
	listed, err := ports.ExtractPorts(pages)
	require.NoError(t, err)
	assert.Equal(t, []ports.Port{*updated}, listed)
	reclaimed := create("10.66.0.2")
	assert.Equal(t, original.FixedIPs, reclaimed.FixedIPs)

	require.NoError(t, ports.Delete(ctx, client, encoded).ExtractErr())
	_, err = ports.Get(ctx, client, original.ID).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
	reused := create("10.66.0.50")
	assert.Equal(t, updated.FixedIPs, reused.FixedIPs)
	_, err = networks.Get(ctx, client, resources.networkID).Extract()
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusServiceUnavailable), "%v", err)
	parent, err := networks.Get(ctx, client, resources.networkID).Extract()
	require.NoError(t, err)
	assert.Equal(t, resources.networkID, parent.ID)
}

// https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/api/definitions/port.py#L51-L79
// https://github.com/openstack/neutron/blob/1f87c5161e006615cdfb487e385db0e1e693d1f8/neutron/conf/policies/port.py#L364-L380
func TestEncodedPortPathsPreserveWireAndRequestGuards(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	provider := authenticate(t, instance)
	secondary := authenticateSecond(t, instance)
	unscoped := unscopedNetworkClient(t, instance.URL)
	resources := createRouterInterfaceResources(t, provider)
	created, err := ports.Create(t.Context(), resources.service, ports.CreateOpts{NetworkID: resources.networkID}).Extract()
	require.NoError(t, err)
	auth := map[string]string{"X-Auth-Token": provider.Token()}
	encoded := strings.Replace(created.ID, "-", "%2D", 1)
	path := portsPath + "/" + encoded
	status, _, canonical := request(t, instance, http.MethodGet, portsPath+"/"+created.ID, "", auth)
	require.Equal(t, http.StatusOK, status, "%s", canonical)
	status, headers, body := request(t, instance, http.MethodGet, path, "", auth)
	if assert.Equal(t, http.StatusOK, status, "%s", body) {
		requireJSON(t, headers)
		assert.JSONEq(t, string(canonical), string(body))
	}
	status, headers, body = request(t, instance, http.MethodPut, path, `{"port":{"name":"wire%2Dport"}}`, auth)
	if assert.Equal(t, http.StatusOK, status, "%s", body) {
		requireJSON(t, headers)
		var result struct {
			Port ports.Port `json:"port"`
		}
		require.NoError(t, json.Unmarshal(body, &result))
		assert.Equal(t, created.ID, result.Port.ID)
		assert.Equal(t, "wire%2Dport", result.Port.Name)
		assert.Equal(t, created.FixedIPs, result.Port.FixedIPs)
	}

	for _, denied := range []struct {
		token string
		code  int
	}{
		{"", http.StatusUnauthorized}, {"invalid", http.StatusUnauthorized},
		{secondary.Token(), http.StatusNotFound},
		{unscoped.ProviderClient.Token(), http.StatusForbidden},
	} {
		for _, method := range []string{http.MethodGet, http.MethodPut, http.MethodDelete} {
			payload := ""
			if method == http.MethodPut {
				payload = `{"port":{"name":"denied"}}`
			}
			status, _, body := request(t, instance, method, path, payload,
				map[string]string{"X-Auth-Token": denied.token})
			assert.Equal(t, denied.code, status, "%s: %s", method, body)
		}
	}
	for _, id := range []string{strings.Replace(created.ID, "-", "%252D", 1), "missing%2Dport"} {
		for _, method := range []string{http.MethodGet, http.MethodPut, http.MethodDelete} {
			payload := ""
			if method == http.MethodPut {
				payload = `{"port":{"name":"missing"}}`
			}
			status, _, body := request(t, instance, method, portsPath+"/"+id, payload, auth)
			assert.Equal(t, http.StatusNotFound, status, "%s: %s", method, body)
		}
	}
	for _, payload := range []string{
		fmt.Sprintf(`{"port":{"network_id":%q}}`, resources.networkID),
		fmt.Sprintf(`{"port":{"fixed_ips":[{"subnet_id":%q}]}}`,
			strings.Replace(resources.subnetID, "-", "%2D", 1)),
	} {
		status, _, body := request(t, instance, http.MethodPut, path, payload, auth)
		assert.Equal(t, http.StatusBadRequest, status, "%s", body)
	}
	status, _, body = request(t, instance, http.MethodDelete, path, `{}`, auth)
	assert.Equal(t, http.StatusBadRequest, status, "%s", body)
	status, _, body = request(t, instance, http.MethodDelete, path, "", auth)
	if assert.Equal(t, http.StatusNoContent, status, "%s", body) {
		assert.Empty(t, body)
	}
}
