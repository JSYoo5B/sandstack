package server_test

import (
	"context"
	"net/http"
	"sort"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/attributestags"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/layer3/routers"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/networks"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/ports"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/subnets"
	"github.com/gophercloud/gophercloud/v2/pagination"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron/blob/67bc7d90880916d27afca40ac976fd6435888fdf/neutron/api/api_common.py#L375-L381
// https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/api/definitions/l3.py#L63-L75
func TestGophercloudSelectsNameSortedRouterForInterfaceAndRename(t *testing.T) {
	instance := startServer(t, "")
	client, err := openstack.NewNetworkV2(authenticate(t, instance), gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	create := func(name string) routers.Router {
		t.Helper()
		created, err := routers.Create(t.Context(), client, routers.CreateOpts{
			Name: name, Description: "preserved router metadata",
		}).Extract()
		require.NoError(t, err)
		require.NoError(t, attributestags.Add(t.Context(), client, "routers", created.ID, "name-sorting").ExtractErr())
		current, err := routers.Get(t.Context(), client, created.ID).Extract()
		require.NoError(t, err)
		return *current
	}
	zulu, alphaA := create("zulu"), create("alpha")
	bravo, alphaB := create("bravo"), create("alpha")
	alphas := []routers.Router{alphaA, alphaB}
	sort.Slice(alphas, func(i, j int) bool { return alphas[i].ID < alphas[j].ID })
	selected, otherAlpha := alphas[0], alphas[1]
	opts := routers.ListOpts{Tags: "name-sorting", SortKey: "name", SortDir: "asc", Limit: 1}
	list := func(options routers.ListOpts) []routers.Router {
		t.Helper()
		pages, err := routers.List(client, options).AllPages(t.Context())
		require.NoError(t, err)
		found, err := routers.ExtractRouters(pages)
		require.NoError(t, err)
		return found
	}
	assert.Equal(t, []routers.Router{selected, otherAlpha, bravo, zulu}, list(opts))
	descending := opts
	descending.SortDir = "desc"
	assert.Equal(t, []routers.Router{zulu, bravo, selected, otherAlpha}, list(descending))
	callbacks := 0
	err = routers.List(client, opts).EachPage(t.Context(), func(_ context.Context, page pagination.Page) (bool, error) {
		callbacks++
		found, err := routers.ExtractRouters(page)
		require.NoError(t, err)
		assert.Equal(t, []routers.Router{selected}, found)
		return false, nil
	})
	require.NoError(t, err)
	assert.Equal(t, 1, callbacks)
	network, err := networks.Create(t.Context(), client, networks.CreateOpts{Name: "selected router network"}).Extract()
	require.NoError(t, err)
	subnet, err := subnets.Create(t.Context(), client, subnets.CreateOpts{
		NetworkID: network.ID, CIDR: "10.94.0.0/24", IPVersion: gophercloud.IPv4,
	}).Extract()
	require.NoError(t, err)
	require.NotEmpty(t, subnet.GatewayIP)
	parent, err := networks.Get(t.Context(), client, network.ID).Extract()
	require.NoError(t, err)
	status, _, body := request(t, instance, http.MethodPut,
		"/_sandstack/network/networks/"+network.ID+"/unavailable-detail", "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	added, err := routers.AddInterface(t.Context(), client, selected.ID, routers.AddInterfaceOpts{SubnetID: subnet.ID}).Extract()
	require.NoError(t, err)
	assert.Equal(t, selected.ID, added.ID)
	assert.Equal(t, subnet.ID, added.SubnetID)
	port, err := ports.Get(t.Context(), client, added.PortID).Extract()
	require.NoError(t, err)
	assert.Equal(t, network.ID, port.NetworkID)
	assert.Equal(t, selected.ID, port.DeviceID)
	assert.Equal(t, "network:router_interface", port.DeviceOwner)
	assert.Equal(t, []ports.IP{{SubnetID: subnet.ID, IPAddress: subnet.GatewayIP}}, port.FixedIPs)
	assert.Equal(t, withoutRevisionState([]routers.Router{selected, otherAlpha, bravo, zulu}), withoutRevisionState(list(opts)))
	name := "delta"
	renamed, err := routers.Update(t.Context(), client, selected.ID, routers.UpdateOpts{Name: name}).Extract()
	require.NoError(t, err)
	want := selected
	want.Name = name
	assert.Equal(t, withoutRevisionState(&want), withoutRevisionState(renamed))
	assert.Equal(t, []routers.Router{otherAlpha, bravo, *renamed, zulu}, list(opts))
	assert.Equal(t, []routers.Router{zulu, *renamed, bravo, otherAlpha}, list(descending))
	currentPort, err := ports.Get(t.Context(), client, port.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, port, currentPort)
	removed, err := routers.RemoveInterface(t.Context(), client, selected.ID,
		routers.RemoveInterfaceOpts{SubnetID: subnet.ID}).Extract()
	require.NoError(t, err)
	assert.Equal(t, added, removed)
	_, err = ports.Get(t.Context(), client, port.ID).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
	pages, err := ports.List(client, ports.ListOpts{NetworkID: network.ID}).AllPages(t.Context())
	require.NoError(t, err)
	remaining, err := ports.ExtractPorts(pages)
	require.NoError(t, err)
	assert.Empty(t, remaining)
	_, err = networks.Get(t.Context(), client, network.ID).Extract()
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusServiceUnavailable), "%v", err)
	recovered, err := networks.Get(t.Context(), client, network.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, parent, recovered)
	for _, expected := range []routers.Router{otherAlpha, bravo, zulu, *renamed} {
		current, err := routers.Get(t.Context(), client, expected.ID).Extract()
		require.NoError(t, err)
		assert.Equal(t, withoutRevisionState(&expected), withoutRevisionState(current))
	}
}
