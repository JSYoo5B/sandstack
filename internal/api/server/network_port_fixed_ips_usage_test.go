package server_test

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/layer3/floatingips"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/layer3/routers"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/ports"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGophercloudFloatingIPChoosesSecondaryFixedIP(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	resources := createFloatingIPResources(t, provider)
	ctx := t.Context()
	port, err := ports.Update(ctx, resources.service, resources.portID, ports.UpdateOpts{
		FixedIPs: []ports.IP{{IPAddress: resources.fixedIP}, {IPAddress: "10.66.0.200"}},
	}).Extract()
	require.NoError(t, err)
	require.Len(t, port.FixedIPs, 2)
	auth := map[string]string{"X-Auth-Token": provider.Token()}

	// https://docs.openstack.org/api-ref/network/v2/#create-floating-ip
	status, headers, body := request(t, instance, http.MethodPost, floatingIPsPath, fmt.Sprintf(
		`{"floatingip":{"floating_network_id":%q,"port_id":%q}}`, resources.externalNetworkID, port.ID), auth)
	require.Equal(t, http.StatusBadRequest, status, "%s", body)
	requireJSON(t, headers)
	assert.JSONEq(t, neutronErrorBody("BadRequest", fmt.Sprintf(
		"Bad floatingip request: Port %s has multiple fixed IPv4 addresses.  "+
			"Must provide a specific IPv4 address when assigning a floating IP.", port.ID)), string(body))

	created, err := floatingips.Create(ctx, resources.service, floatingips.CreateOpts{
		FloatingNetworkID: resources.externalNetworkID, PortID: port.ID, FixedIP: "10.66.0.200",
	}).Extract()
	require.NoError(t, err)
	assert.Equal(t, "10.66.0.200", created.FixedIP)
	assert.Equal(t, port.ID, created.PortID)
}

func TestRouterInterfaceByPortWithSeveralFixedIPsWire(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	resources := createRouterInterfaceResources(t, provider)
	ctx := t.Context()
	port, err := ports.Create(ctx, resources.service, ports.CreateOpts{
		NetworkID: resources.networkID,
		FixedIPs:  []ports.IP{{SubnetID: resources.subnetID}, {SubnetID: resources.subnetID}},
	}).Extract()
	require.NoError(t, err)
	auth := map[string]string{"X-Auth-Token": provider.Token()}

	// https://docs.openstack.org/api-ref/network/v2/#add-interface-to-router
	status, headers, body := request(t, instance, http.MethodPut,
		routersPath+"/"+resources.routerID+"/add_router_interface", fmt.Sprintf(`{"port_id":%q}`, port.ID), auth)
	require.Equal(t, http.StatusBadRequest, status, "%s", body)
	requireJSON(t, headers)
	assert.JSONEq(t, neutronErrorBody("BadRequest",
		"Bad router request: Cannot have multiple IPv4 subnets on router port."), string(body))

	_, err = routers.AddInterface(ctx, resources.service, resources.routerID, routers.AddInterfaceOpts{
		PortID: port.ID,
	}).Extract()
	require.Error(t, err)
	stored, err := ports.Get(ctx, resources.service, port.ID).Extract()
	require.NoError(t, err)
	assert.Empty(t, stored.DeviceID)
	assert.Empty(t, stored.DeviceOwner)
}
