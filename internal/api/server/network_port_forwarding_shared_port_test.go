package server_test

import (
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/layer3/floatingips"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/layer3/portforwarding"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/ports"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/services/portforwarding/pf_plugin.py#L352-L372
func TestGophercloudForwardsToPortWithFloatingIP(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	resources := createFloatingIPResources(t, provider)
	client := resources.service
	ctx := t.Context()
	bound, err := ports.Create(ctx, client, ports.CreateOpts{NetworkID: resources.networkID}).Extract()
	require.NoError(t, err)
	associated, err := floatingips.Create(ctx, client, floatingips.CreateOpts{
		FloatingNetworkID: resources.externalNetworkID, PortID: bound.ID,
	}).Extract()
	require.NoError(t, err)
	forwarding, err := floatingips.Create(ctx, client, floatingips.CreateOpts{
		FloatingNetworkID: resources.externalNetworkID,
	}).Extract()
	require.NoError(t, err)
	address := bound.FixedIPs[0].IPAddress

	created, err := portforwarding.Create(ctx, client, forwarding.ID, portforwarding.CreateOpts{
		ExternalPort: 2222, InternalPort: 22, Protocol: "tcp",
		InternalPortID: bound.ID, InternalIPAddress: address,
	}).Extract()
	require.NoError(t, err)
	movable, err := portforwarding.Create(ctx, client, forwarding.ID, portforwarding.CreateOpts{
		ExternalPort: 8080, InternalPort: 80, Protocol: "tcp",
		InternalPortID: resources.portID, InternalIPAddress: resources.fixedIP,
	}).Extract()
	require.NoError(t, err)
	status, moved := networkPolicySend(t, instance, http.MethodPut,
		floatingIPsPath+"/"+forwarding.ID+"/port_forwardings/"+movable.ID,
		`{"port_forwarding":{"internal_port_id":"`+bound.ID+`"}}`, provider.Token())
	retained, err := floatingips.Get(ctx, client, associated.ID).Extract()
	require.NoError(t, err)

	assert.Equal(t, bound.ID, created.InternalPortID)
	assert.Equal(t, http.StatusOK, status, "%s", moved)
	assert.Contains(t, string(moved), `"internal_ip_address":"`+address+`"`)
	assert.Equal(t, bound.ID, retained.PortID)
	assert.Equal(t, "ACTIVE", retained.Status)
}
