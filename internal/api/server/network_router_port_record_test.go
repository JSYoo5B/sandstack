package server_test

import (
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/layer3/routers"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/ports"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/l3_db.py
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/objects/ports.py
func TestRouterInterfaceRecordSurvivesPortDeviceUpdate(t *testing.T) {
	instance := startServer(t, "")
	resources := createRouterInterfaceResources(t, authenticate(t, instance))
	admin := issueAdminToken(t, instance, "").ID
	client, ctx := resources.service, t.Context()
	router, err := routers.Create(ctx, client, routers.CreateOpts{}).Extract()
	require.NoError(t, err)
	attached, err := routers.AddInterface(ctx, client, router.ID,
		routers.AddInterfaceOpts{SubnetID: resources.subnetID}).Extract()
	require.NoError(t, err)
	client.ProviderClient.SetToken(admin)
	empty := ""

	_, err = ports.Update(ctx, client, attached.PortID, ports.UpdateOpts{DeviceOwner: &empty, DeviceID: &empty}).Extract()

	require.NoError(t, err)
	status, body := networkPolicySend(t, instance, http.MethodDelete, routersPath+"/"+router.ID, "", admin)
	assert.Equal(t, http.StatusConflict, status, "%s", body)
	assert.Contains(t, string(body), `"RouterInUse"`)
}

func TestPortDeviceUpdateDoesNotCreateRouterInterface(t *testing.T) {
	instance := startServer(t, "")
	resources := createRouterInterfaceResources(t, authenticate(t, instance))
	admin := issueAdminToken(t, instance, "").ID
	client, ctx := resources.service, t.Context()
	router, err := routers.Create(ctx, client, routers.CreateOpts{}).Extract()
	require.NoError(t, err)
	port, err := ports.Create(ctx, client, ports.CreateOpts{NetworkID: resources.networkID}).Extract()
	require.NoError(t, err)
	client.ProviderClient.SetToken(admin)
	owner := "network:router_interface"

	_, err = ports.Update(ctx, client, port.ID, ports.UpdateOpts{DeviceOwner: &owner, DeviceID: &router.ID}).Extract()

	require.NoError(t, err)
	status, body := networkPolicySend(t, instance, http.MethodDelete, portsPath+"/"+port.ID, "", admin)
	assert.Equal(t, http.StatusConflict, status, "%s", body)
	require.NoError(t, routers.Delete(ctx, client, router.ID).ExtractErr())
	assert.NoError(t, ports.Delete(ctx, client, port.ID).ExtractErr())
}
