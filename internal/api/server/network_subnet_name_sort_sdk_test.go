package server_test

import (
	"context"
	"fmt"
	"net/http"
	"net/netip"
	"sort"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/networks"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/ports"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/subnets"
	"github.com/gophercloud/gophercloud/v2/pagination"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron/blob/67bc7d90880916d27afca40ac976fd6435888fdf/neutron/api/api_common.py#L375-L381
// https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/api/definitions/subnet.py#L34-L47
func TestGophercloudSelectsNameSortedSubnetForPortAllocationAndRename(t *testing.T) {
	instance := startServer(t, "")
	client, err := openstack.NewNetworkV2(authenticate(t, instance), gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	network, err := networks.Create(t.Context(), client, networks.CreateOpts{Name: "subnet name selection"}).Extract()
	require.NoError(t, err)
	create := func(name string, index int) subnets.Subnet {
		t.Helper()
		created, err := subnets.Create(t.Context(), client, subnets.CreateOpts{
			NetworkID: network.ID, Name: name, Description: "preserved subnet metadata",
			CIDR: fmt.Sprintf("10.93.%d.0/24", index), IPVersion: gophercloud.IPv4,
			DNSNameservers: []string{"1.1.1.1"},
		}).Extract()
		require.NoError(t, err)
		current, err := subnets.Get(t.Context(), client, created.ID).Extract()
		require.NoError(t, err)
		return *current
	}
	zulu, alphaA := create("zulu", 0), create("alpha", 1)
	bravo, alphaB := create("bravo", 2), create("alpha", 3)
	alphas := []subnets.Subnet{alphaA, alphaB}
	sort.Slice(alphas, func(i, j int) bool { return alphas[i].ID < alphas[j].ID })
	selected, otherAlpha := alphas[0], alphas[1]
	opts := subnets.ListOpts{NetworkID: network.ID, SortKey: "name", SortDir: "asc", Limit: 1}
	list := func(options subnets.ListOpts) []subnets.Subnet {
		t.Helper()
		pages, err := subnets.List(client, options).AllPages(t.Context())
		require.NoError(t, err)
		found, err := subnets.ExtractSubnets(pages)
		require.NoError(t, err)
		return found
	}
	assert.Equal(t, []subnets.Subnet{selected, otherAlpha, bravo, zulu}, list(opts))
	descending := opts
	descending.SortDir = "desc"
	assert.Equal(t, []subnets.Subnet{zulu, bravo, selected, otherAlpha}, list(descending))
	parent, err := networks.Get(t.Context(), client, network.ID).Extract()
	require.NoError(t, err)
	status, _, body := request(t, instance, http.MethodPut,
		"/_sandstack/network/networks/"+network.ID+"/unavailable-detail", "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	callbacks := 0
	err = subnets.List(client, opts).EachPage(t.Context(), func(_ context.Context, page pagination.Page) (bool, error) {
		callbacks++
		found, err := subnets.ExtractSubnets(page)
		require.NoError(t, err)
		assert.Equal(t, []subnets.Subnet{selected}, found)
		return false, nil
	})
	require.NoError(t, err)
	assert.Equal(t, 1, callbacks)
	createdPort, err := ports.Create(t.Context(), client, ports.CreateOpts{
		NetworkID: network.ID, Name: "name selected subnet port",
		FixedIPs: []ports.IP{{SubnetID: selected.ID}},
	}).Extract()
	require.NoError(t, err)
	port, err := ports.Get(t.Context(), client, createdPort.ID).Extract()
	require.NoError(t, err)
	require.Len(t, port.FixedIPs, 1)
	assert.Equal(t, selected.ID, port.FixedIPs[0].SubnetID)
	require.NotEmpty(t, port.FixedIPs[0].IPAddress)
	prefix, err := netip.ParsePrefix(selected.CIDR)
	require.NoError(t, err)
	address, err := netip.ParseAddr(port.FixedIPs[0].IPAddress)
	require.NoError(t, err)
	assert.True(t, prefix.Contains(address), "allocated address must belong to the selected subnet")
	assert.Equal(t, network.ID, port.NetworkID)
	name := "delta"
	renamed, err := subnets.Update(t.Context(), client, selected.ID, subnets.UpdateOpts{Name: &name}).Extract()
	require.NoError(t, err)
	want := selected
	want.Name = name
	assert.Equal(t, withoutRevisionState(&want), withoutRevisionState(renamed))
	assert.Equal(t, []subnets.Subnet{otherAlpha, bravo, *renamed, zulu}, list(opts))
	assert.Equal(t, []subnets.Subnet{zulu, *renamed, bravo, otherAlpha}, list(descending))
	_, err = networks.Get(t.Context(), client, network.ID).Extract()
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusServiceUnavailable), "%v", err)
	recovered, err := networks.Get(t.Context(), client, network.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, withoutRevisionState(parent), withoutRevisionState(recovered))
	for _, expected := range []subnets.Subnet{otherAlpha, bravo, zulu, *renamed} {
		current, err := subnets.Get(t.Context(), client, expected.ID).Extract()
		require.NoError(t, err)
		assert.Equal(t, &expected, current)
	}
	currentPort, err := ports.Get(t.Context(), client, port.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, port, currentPort)
}
