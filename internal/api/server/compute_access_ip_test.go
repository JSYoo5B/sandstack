package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/helpers.py#L91-L94
func TestNovaAccessIPCreateWire(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	projectPath := computePath + "/" + routerProjectID(t, provider)
	auth := map[string]string{"X-Auth-Token": provider.Token()}
	create := func(fields string) (int, http.Header, []byte) {
		t.Helper()
		body := `{"server":{"name":"web","imageRef":"` + fixtureImageID + `","flavorRef":"1",` + fields + `}}`
		return request(t, instance, http.MethodPost, projectPath+"/servers", body, auth)
	}

	for _, fields := range []string{
		`"accessIPv4":null`, `"accessIPv4":""`, `"accessIPv4":"2001:db8::1"`, `"accessIPv4":"192.000.2.1"`,
		`"accessIPv6":"192.0.2.1"`, `"accessIPv6":"fe80::1%eth0"`,
	} {
		status, headers, response := create(fields)
		requireNovaFault(t, http.StatusBadRequest, "badRequest", status, headers, response)
	}
	status, _, response := create(`"accessIPv4":"192.0.2.1","accessIPv6":"2001:DB8:0::1"`)
	require.Equal(t, http.StatusAccepted, status, string(response))
	var created wireCreatedServer
	require.NoError(t, json.Unmarshal(response, &created))
	var id string
	require.NoError(t, json.Unmarshal(created.Server["id"], &id))

	status, _, response = request(t, instance, http.MethodGet, projectPath+"/servers/"+id, "", auth)

	require.Equal(t, http.StatusOK, status, string(response))
	assert.Contains(t, string(response), `"accessIPv4":"192.0.2.1"`)
	assert.Contains(t, string(response), `"accessIPv6":"2001:db8::1"`)
	admin := issueAdminToken(t, instance, "").ID
	status, _, response = computeVersionCall(t, instance, admin, "2.1", http.MethodGet,
		"/servers?all_tenants=1&access_ip_v4=%5E192", "")
	require.Equal(t, http.StatusOK, status, string(response))
	assert.Contains(t, string(response), id)
	assert.NotContains(t, string(response), fixtureServerID)
}

func TestGophercloudSetsNovaAccessIPs(t *testing.T) {
	instance := startServer(t, "")
	clients := newBootClients(t, instance)
	prepareBootNetwork(t, clients.network)
	ctx := t.Context()
	created, err := servers.Create(ctx, clients.compute, servers.CreateOpts{
		Name: "web", ImageRef: fixtureImageID, FlavorRef: "1", AccessIPv4: "192.0.2.1",
	}, nil).Extract()
	require.NoError(t, err)

	updated, err := servers.Update(ctx, clients.compute, created.ID, servers.UpdateOpts{
		AccessIPv6: "2001:db8::2",
	}).Extract()
	require.NoError(t, err)
	assert.Equal(t, "192.0.2.1", updated.AccessIPv4)
	assert.Equal(t, "2001:db8::2", updated.AccessIPv6)

	rebuilt, err := servers.Rebuild(ctx, clients.compute, created.ID, servers.RebuildOpts{
		ImageRef: fixtureImageID, AccessIPv4: "192.0.2.9",
	}).Extract()
	require.NoError(t, err)
	assert.Equal(t, "192.0.2.9", rebuilt.AccessIPv4)
	assert.Equal(t, "2001:db8::2", rebuilt.AccessIPv6)
}
