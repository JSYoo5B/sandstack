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
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/subnets"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://www.rfc-editor.org/rfc/rfc3986#section-2.3
// https://github.com/openstack/neutron/blob/1f87c5161e006615cdfb487e385db0e1e693d1f8/neutron/db/db_base_plugin_v2.py#L503-L642
func TestGophercloudUsesEncodedNetworkPathsForLiveMutationsAndDeletion(t *testing.T) {
	instance := startServer(t, "")
	client := newBootClients(t, instance).network
	ctx := t.Context()
	baseline, err := networks.Create(ctx, client, networks.CreateOpts{Name: "original-network"}).Extract()
	require.NoError(t, err)
	encoded := strings.Replace(baseline.ID, "-", "%2D", 1)
	read, err := networks.Get(ctx, client, encoded).Extract()
	require.NoError(t, err)
	assert.Equal(t, baseline, read)
	admin := map[string]string{"X-SandStack-Admin-Token": adminToken}
	control := "/_sandstack/network/networks/" + baseline.ID
	for _, suffix := range []string{"/stale-detail", "/unavailable-detail", "/fault"} {
		status, _, body := request(t, instance, http.MethodPut, control+suffix, "", admin)
		require.Equal(t, http.StatusNoContent, status, "%s", body)
	}
	name := "renamed%2Dnetwork"
	updated, err := networks.Update(ctx, client, encoded, networks.UpdateOpts{Name: &name}).Extract()
	require.NoError(t, err)
	assert.Equal(t, baseline.ID, updated.ID)
	assert.Equal(t, name, updated.Name)
	assert.Equal(t, "DOWN", updated.Status)
	pages, err := networks.List(client, networks.ListOpts{Name: name}).AllPages(ctx)
	require.NoError(t, err)
	listed, err := networks.ExtractNetworks(pages)
	require.NoError(t, err)
	assert.Equal(t, []networks.Network{*updated}, listed)

	_, err = networks.Get(ctx, client, encoded).Extract()
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusServiceUnavailable), "%v", err)
	stale, err := networks.Get(ctx, client, encoded).Extract()
	require.NoError(t, err)
	assert.Equal(t, baseline, stale)
	status, _, body := request(t, instance, http.MethodDelete, control+"/stale-detail", "", admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	current, err := networks.Get(ctx, client, encoded).Extract()
	require.NoError(t, err)
	assert.Equal(t, updated, current)
	status, _, body = request(t, instance, http.MethodDelete, control+"/fault", "", admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	current, err = networks.Get(ctx, client, encoded).Extract()
	require.NoError(t, err)
	assert.Equal(t, name, current.Name)
	assert.Equal(t, "ACTIVE", current.Status)

	subnet, err := subnets.Create(ctx, client, subnets.CreateOpts{
		NetworkID: baseline.ID, CIDR: "10.90.0.0/24", IPVersion: gophercloud.IPv4,
	}).Extract()
	require.NoError(t, err)
	port, err := ports.Create(ctx, client, ports.CreateOpts{NetworkID: baseline.ID}).Extract()
	require.NoError(t, err)
	err = networks.Delete(ctx, client, encoded).ExtractErr()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusConflict), "%v", err)
	require.NoError(t, ports.Delete(ctx, client, port.ID).ExtractErr())
	require.NoError(t, networks.Delete(ctx, client, encoded).ExtractErr())
	_, err = networks.Get(ctx, client, baseline.ID).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
	_, err = subnets.Get(ctx, client, subnet.ID).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
}

// https://github.com/openstack/neutron/blob/1f87c5161e006615cdfb487e385db0e1e693d1f8/neutron/conf/policies/network.py#L196-L215
func TestEncodedNetworkPathsPreserveVisibilityAndRequestGuards(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	provider := authenticate(t, instance)
	secondary := authenticateSecond(t, instance)
	client := newBootClients(t, instance).network
	unscoped := unscopedNetworkClient(t, instance.URL)
	created, err := networks.Create(t.Context(), client, networks.CreateOpts{Name: "wire-path-network"}).Extract()
	require.NoError(t, err)
	encoded := strings.Replace(created.ID, "-", "%2D", 1)
	auth := map[string]string{"X-Auth-Token": provider.Token()}
	path := networksPath + "/" + encoded
	status, _, canonical := request(t, instance, http.MethodGet, networksPath+"/"+created.ID, "", auth)
	require.Equal(t, http.StatusOK, status, "%s", canonical)
	status, _, body := request(t, instance, http.MethodGet, path, "", auth)
	if assert.Equal(t, http.StatusOK, status, "%s", body) {
		assert.JSONEq(t, string(canonical), string(body))
	}
	status, _, body = request(t, instance, http.MethodPut, path, `{"network":{"name":"wire%2Dname"}}`, auth)
	if assert.Equal(t, http.StatusOK, status, "%s", body) {
		var result struct {
			Network networks.Network `json:"network"`
		}
		require.NoError(t, json.Unmarshal(body, &result))
		assert.Equal(t, created.ID, result.Network.ID)
		assert.Equal(t, "wire%2Dname", result.Network.Name)
	}
	status, _, body = request(t, instance, http.MethodDelete, path, "", auth)
	if assert.Equal(t, http.StatusNoContent, status, "%s", body) {
		assert.Empty(t, body)
	}

	private := strings.Replace(fixtureNetworkID, "-", "%2D", 1)
	external := strings.Replace(externalNetworkID, "-", "%2D", 1)
	for _, token := range []string{provider.Token(), secondary.Token(), unscoped.ProviderClient.Token()} {
		status, _, body := request(t, instance, http.MethodGet, networksPath+"/"+external, "",
			map[string]string{"X-Auth-Token": token})
		assert.Equal(t, http.StatusOK, status, "%s", body)
	}
	for _, denied := range []struct {
		token       string
		id          string
		get, mutate int
	}{
		{"", private, 401, 401}, {"invalid", private, 401, 401},
		{secondary.Token(), private, 404, 404},
		{unscoped.ProviderClient.Token(), private, 404, 403},
		{provider.Token(), external, 200, 403},
	} {
		for _, method := range []string{http.MethodGet, http.MethodPut, http.MethodDelete} {
			payload, expected := "", denied.get
			if method != http.MethodGet {
				expected = denied.mutate
			}
			if method == http.MethodPut {
				payload = `{"network":{"name":"unauthorized"}}`
			}
			status, _, body := request(t, instance, method, networksPath+"/"+denied.id, payload,
				map[string]string{"X-Auth-Token": denied.token})
			assert.Equal(t, expected, status, "%s %s: %s", method, denied.id, body)
		}
	}
	for _, id := range []string{strings.Replace(fixtureNetworkID, "-", "%252D", 1), "missing%2Dnetwork"} {
		for _, method := range []string{http.MethodGet, http.MethodPut, http.MethodDelete} {
			payload := ""
			if method == http.MethodPut {
				payload = `{"network":{"name":"unknown"}}`
			}
			status, _, body := request(t, instance, method, networksPath+"/"+id, payload, auth)
			assert.Equal(t, http.StatusNotFound, status, "%s", body)
		}
	}
	status, _, body = request(t, instance, http.MethodGet, networksPath+"/"+private+"?fields=id", "", auth)
	assert.Equal(t, http.StatusBadRequest, status, "%s", body)
	status, _, body = request(t, instance, http.MethodDelete, networksPath+"/"+private, `{}`, auth)
	assert.Equal(t, http.StatusBadRequest, status, "%s", body)
	projectID := tokenProjectID(t, provider)
	literalProject := fmt.Sprintf("%%%02X%s", projectID[0], projectID[1:])
	status, _, body = request(t, instance, http.MethodPost, networksPath,
		fmt.Sprintf(`{"network":{"project_id":%q}}`, literalProject), auth)
	assert.Equal(t, http.StatusBadRequest, status, "%s", body)
}
