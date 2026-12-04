package server_test

import (
	"context"
	"net/http"
	"sort"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/attributestags"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/networks"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/ports"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/subnets"
	"github.com/gophercloud/gophercloud/v2/pagination"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron/blob/67bc7d90880916d27afca40ac976fd6435888fdf/neutron/api/api_common.py#L375-L381
func TestGophercloudSelectsNameSortedNetworkForPortCreationAndRename(t *testing.T) {
	instance := startServer(t, "")
	client, err := openstack.NewNetworkV2(authenticate(t, instance), gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	create := func(name string) networks.Network {
		t.Helper()
		created, err := networks.Create(t.Context(), client, networks.CreateOpts{
			Name: name, Description: "name selection metadata",
		}).Extract()
		require.NoError(t, err)
		require.NoError(t, attributestags.Add(t.Context(), client, "networks", created.ID, "name-sorting").ExtractErr())
		current, err := networks.Get(t.Context(), client, created.ID).Extract()
		require.NoError(t, err)
		return *current
	}
	zulu, alphaA := create("zulu"), create("alpha")
	bravo, alphaB := create("bravo"), create("alpha")
	alphas := []networks.Network{alphaA, alphaB}
	sort.Slice(alphas, func(i, j int) bool { return alphas[i].ID < alphas[j].ID })
	selected, otherAlpha := alphas[0], alphas[1]
	opts := networks.ListOpts{Tags: "name-sorting", SortKey: "name", SortDir: "asc", Limit: 1}
	list := func(options networks.ListOpts) []networks.Network {
		t.Helper()
		pages, err := networks.List(client, options).AllPages(t.Context())
		require.NoError(t, err)
		found, err := networks.ExtractNetworks(pages)
		require.NoError(t, err)
		return found
	}
	assert.Equal(t, []networks.Network{selected, otherAlpha, bravo, zulu}, list(opts))
	descending := opts
	descending.SortDir = "desc"
	// Native name direction does not reverse the appended ascending ID tie-break.
	assert.Equal(t, []networks.Network{zulu, bravo, selected, otherAlpha}, list(descending))
	callbacks := 0
	err = networks.List(client, opts).EachPage(t.Context(), func(_ context.Context, page pagination.Page) (bool, error) {
		callbacks++
		found, err := networks.ExtractNetworks(page)
		require.NoError(t, err)
		assert.Equal(t, []networks.Network{selected}, found)
		return false, nil
	})
	require.NoError(t, err)
	assert.Equal(t, 1, callbacks)
	subnet, err := subnets.Create(t.Context(), client, subnets.CreateOpts{
		NetworkID: selected.ID, CIDR: "10.92.0.0/24", IPVersion: gophercloud.IPv4,
	}).Extract()
	require.NoError(t, err)
	baseline, err := networks.Get(t.Context(), client, selected.ID).Extract()
	require.NoError(t, err)
	want := selected
	want.Subnets = []string{subnet.ID}
	assert.Equal(t, withoutRevisionState(&want), withoutRevisionState(baseline))
	status, _, body := request(t, instance, http.MethodPut,
		"/_sandstack/network/networks/"+selected.ID+"/unavailable-detail", "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	port, err := ports.Create(t.Context(), client, ports.CreateOpts{
		NetworkID: selected.ID, Name: "selected network port",
		FixedIPs: []ports.IP{{SubnetID: subnet.ID}},
	}).Extract()
	require.NoError(t, err)
	assert.Equal(t, selected.ID, port.NetworkID)
	require.Len(t, port.FixedIPs, 1)
	assert.Equal(t, subnet.ID, port.FixedIPs[0].SubnetID)
	assert.Equal(t, []networks.Network{*baseline, otherAlpha, bravo, zulu}, list(opts))
	name := "delta"
	renamed, err := networks.Update(t.Context(), client, selected.ID, networks.UpdateOpts{Name: &name}).Extract()
	require.NoError(t, err)
	want = *baseline
	want.Name = name
	assert.Equal(t, withoutRevisionState(&want), withoutRevisionState(renamed))
	assert.Equal(t, []networks.Network{otherAlpha, bravo, *renamed, zulu}, list(opts))
	assert.Equal(t, []networks.Network{zulu, *renamed, bravo, otherAlpha}, list(descending))
	_, err = networks.Get(t.Context(), client, selected.ID).Extract()
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusServiceUnavailable), "%v", err)
	recovered, err := networks.Get(t.Context(), client, selected.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, renamed, recovered)
	for _, expected := range []networks.Network{otherAlpha, bravo, zulu} {
		current, err := networks.Get(t.Context(), client, expected.ID).Extract()
		require.NoError(t, err)
		assert.Equal(t, &expected, current)
	}
}
