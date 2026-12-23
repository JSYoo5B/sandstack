package server_test

import (
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/security/groups"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/ports"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/network/security_group_api.py#L587-L648
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/securitygroups_db.py#L1204-L1234
func TestAddSecurityGroupStopsAtAPortHoldingAHiddenGroupWire(t *testing.T) {
	instance := startServer(t, "")
	clients := newBootClients(t, instance)
	admin := issueAdminToken(t, instance, "").ID
	adminNetwork := adminNetworkClient(t, instance.URL, admin)
	other := createGrantProject(t, instance, admin, "group-owner", "default")
	ctx := t.Context()
	prepareBootNetwork(t, clients.network)
	serverID := bootImageServer(t, clients.compute, "web", fixtureImageID)
	first := serverPorts(t, clients.network, serverID)[0]
	second, err := ports.Create(ctx, clients.network, ports.CreateOpts{NetworkID: first.NetworkID}).Extract()
	require.NoError(t, err)
	status, _, body := request(t, instance, http.MethodPost, computePath+"/servers/"+serverID+"/os-interface",
		`{"interfaceAttachment":{"port_id":"`+second.ID+`"}}`,
		map[string]string{"X-Auth-Token": clients.compute.Token()})
	require.Equal(t, http.StatusOK, status, "%s", body)
	hidden, err := groups.Create(ctx, adminNetwork, groups.CreateOpts{Name: "hidden", ProjectID: other}).Extract()
	require.NoError(t, err)
	_, err = ports.Update(ctx, adminNetwork, second.ID, ports.UpdateOpts{SecurityGroups: &[]string{hidden.ID}}).Extract()
	require.NoError(t, err)
	web, err := groups.Create(ctx, clients.network, groups.CreateOpts{Name: "web"}).Extract()
	require.NoError(t, err)

	status, _, body = request(t, instance, http.MethodPost, computePath+"/servers/"+serverID+"/action",
		`{"addSecurityGroup":{"name":"web"}}`, map[string]string{"X-Auth-Token": clients.compute.Token()})

	require.Equal(t, http.StatusInternalServerError, status, "%s", body)
	assert.JSONEq(t, `{"computeFault":{"code":500,"message":"Unexpected API Error. Please report this at `+
		`http://bugs.launchpad.net/nova/ and attach the Nova API log if possible.\n`+
		`<class 'neutronclient.common.exceptions.NotFound'>"}}`, string(body))
	changed, err := ports.Get(ctx, clients.network, first.ID).Extract()
	require.NoError(t, err)
	assert.Contains(t, changed.SecurityGroups, web.ID)
	kept, err := ports.Get(ctx, clients.network, second.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, []string{hidden.ID}, kept.SecurityGroups)
	_, err = servers.Get(ctx, clients.compute, serverID).Extract()
	require.NoError(t, err)
}
