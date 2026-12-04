package server_test

import (
	"context"
	"net/http"
	"sort"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/attributestags"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/security/groups"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/networks"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/ports"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/subnets"
	"github.com/gophercloud/gophercloud/v2/pagination"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron/blob/67bc7d90880916d27afca40ac976fd6435888fdf/neutron/db/securitygroups_db.py#L165-L199
// https://github.com/openstack/neutron/blob/67bc7d90880916d27afca40ac976fd6435888fdf/neutron/objects/base.py#L132-L141
func TestGophercloudPagesSecurityGroupsThenAssignsSelectedGroupToPort(t *testing.T) {
	instance := startServer(t, "")
	client, err := openstack.NewNetworkV2(authenticate(t, instance), gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	var all []groups.SecGroup
	for range 4 {
		created, err := groups.Create(t.Context(), client, groups.CreateOpts{
			Name: "paged group", Description: "preserved initial metadata",
		}).Extract()
		require.NoError(t, err)
		require.Len(t, created.Rules, 2)
		all = append(all, *created)
	}
	sort.Slice(all, func(i, j int) bool { return all[i].ID < all[j].ID })
	var candidates []groups.SecGroup
	for i, group := range all {
		if i == 1 {
			continue // A visible group excluded by the tag remains a marker anchor.
		}
		require.NoError(t, attributestags.Add(t.Context(), client, "security-groups", group.ID, "page-choice").ExtractErr())
		current, err := groups.Get(t.Context(), client, group.ID).Extract()
		require.NoError(t, err)
		candidates = append(candidates, *current)
	}
	opts := groups.ListOpts{Tags: "page-choice", Limit: 1}
	list := func(options groups.ListOpts) []groups.SecGroup {
		t.Helper()
		pages, err := groups.List(client, options).AllPages(t.Context())
		require.NoError(t, err)
		found, err := groups.ExtractGroups(pages)
		require.NoError(t, err)
		return found
	}
	assert.Equal(t, candidates, list(opts))
	marked := opts
	marked.Marker = candidates[0].ID
	assert.Equal(t, candidates[1:], list(marked))
	marked.Marker = all[1].ID
	assert.Equal(t, candidates[1:], list(marked))
	marked.Marker = missingNetworkMarker
	assert.Equal(t, candidates, list(marked))
	network, err := networks.Create(t.Context(), client, networks.CreateOpts{Name: "group page binding"}).Extract()
	require.NoError(t, err)
	subnet, err := subnets.Create(t.Context(), client, subnets.CreateOpts{
		NetworkID: network.ID, CIDR: "10.95.0.0/24", IPVersion: gophercloud.IPv4,
	}).Extract()
	require.NoError(t, err)
	parent, err := networks.Get(t.Context(), client, network.ID).Extract()
	require.NoError(t, err)
	status, _, body := request(t, instance, http.MethodPut,
		"/_sandstack/network/networks/"+network.ID+"/unavailable-detail", "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	var selected groups.SecGroup
	callbacks := 0
	err = groups.List(client, opts).EachPage(t.Context(), func(_ context.Context, page pagination.Page) (bool, error) {
		callbacks++
		found, err := groups.ExtractGroups(page)
		require.NoError(t, err)
		require.Len(t, found, 1)
		selected = found[0]
		assert.Equal(t, candidates[0], selected)
		return false, nil
	})
	require.NoError(t, err)
	assert.Equal(t, 1, callbacks)
	require.NotEmpty(t, selected.ID)
	assigned := []string{selected.ID}
	port, err := ports.Create(t.Context(), client, ports.CreateOpts{
		NetworkID: network.ID, Name: "selected group port", SecurityGroups: &assigned,
		FixedIPs: []ports.IP{{SubnetID: subnet.ID}},
	}).Extract()
	require.NoError(t, err)
	assert.Equal(t, assigned, port.SecurityGroups)
	require.Len(t, port.FixedIPs, 1)
	assert.Equal(t, subnet.ID, port.FixedIPs[0].SubnetID)
	require.NotEmpty(t, port.FixedIPs[0].IPAddress)
	description := "updated choice%2F+metadata"
	updated, err := groups.Update(t.Context(), client, selected.ID, groups.UpdateOpts{Description: &description}).Extract()
	require.NoError(t, err)
	want := selected
	want.Description = description
	assert.Equal(t, withoutRevisionState(&want), withoutRevisionState(updated))
	candidates[0] = *updated
	assert.Equal(t, candidates, list(opts))
	currentPort, err := ports.Get(t.Context(), client, port.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, port, currentPort)
	_, err = networks.Get(t.Context(), client, network.ID).Extract()
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusServiceUnavailable), "%v", err)
	recovered, err := networks.Get(t.Context(), client, network.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, parent, recovered)
	for _, expected := range candidates {
		current, err := groups.Get(t.Context(), client, expected.ID).Extract()
		require.NoError(t, err)
		assert.Equal(t, &expected, current)
	}
}
