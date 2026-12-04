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

// https://github.com/openstack/neutron/blob/67bc7d90880916d27afca40ac976fd6435888fdf/neutron/extensions/securitygroup.py#L215-L227
// https://github.com/openstack/neutron/blob/67bc7d90880916d27afca40ac976fd6435888fdf/neutron/api/api_common.py#L375-L381
func TestGophercloudSelectsNameSortedSecurityGroupAndPreservesPortAssignment(t *testing.T) {
	instance := startServer(t, "")
	client, err := openstack.NewNetworkV2(authenticate(t, instance), gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	create := func(name string) groups.SecGroup {
		t.Helper()
		created, err := groups.Create(t.Context(), client, groups.CreateOpts{
			Name: name, Description: "preserved group metadata",
		}).Extract()
		require.NoError(t, err)
		require.Len(t, created.Rules, 2)
		require.NoError(t, attributestags.Add(t.Context(), client, "security-groups", created.ID, "name-choice").ExtractErr())
		current, err := groups.Get(t.Context(), client, created.ID).Extract()
		require.NoError(t, err)
		return *current
	}
	zulu, alphaA := create("zulu"), create("alpha")
	bravo, alphaB := create("bravo"), create("alpha")
	alphas := []groups.SecGroup{alphaA, alphaB}
	sort.Slice(alphas, func(i, j int) bool { return alphas[i].ID < alphas[j].ID })
	firstAlpha, otherAlpha := alphas[0], alphas[1]
	opts := groups.ListOpts{Tags: "name-choice", SortKey: "name", SortDir: "asc", Limit: 1}
	list := func(options groups.ListOpts) []groups.SecGroup {
		t.Helper()
		pages, err := groups.List(client, options).AllPages(t.Context())
		require.NoError(t, err)
		found, err := groups.ExtractGroups(pages)
		require.NoError(t, err)
		return found
	}
	assert.Equal(t, []groups.SecGroup{firstAlpha, otherAlpha, bravo, zulu}, list(opts))
	descending := opts
	descending.SortDir = "desc"
	assert.Equal(t, []groups.SecGroup{zulu, bravo, firstAlpha, otherAlpha}, list(descending))
	network, err := networks.Create(t.Context(), client, networks.CreateOpts{Name: "group sort binding"}).Extract()
	require.NoError(t, err)
	subnet, err := subnets.Create(t.Context(), client, subnets.CreateOpts{
		NetworkID: network.ID, CIDR: "10.96.0.0/24", IPVersion: gophercloud.IPv4,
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
		assert.Equal(t, firstAlpha, selected)
		return false, nil
	})
	require.NoError(t, err)
	assert.Equal(t, 1, callbacks)
	require.NotEmpty(t, selected.ID)
	assigned := []string{selected.ID}
	createdPort, err := ports.Create(t.Context(), client, ports.CreateOpts{
		NetworkID: network.ID, Name: "name selected group port", SecurityGroups: &assigned,
		FixedIPs: []ports.IP{{SubnetID: subnet.ID}},
	}).Extract()
	require.NoError(t, err)
	port, err := ports.Get(t.Context(), client, createdPort.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, assigned, port.SecurityGroups)
	require.Len(t, port.FixedIPs, 1)
	assert.Equal(t, subnet.ID, port.FixedIPs[0].SubnetID)
	require.NotEmpty(t, port.FixedIPs[0].IPAddress)
	renamed, err := groups.Update(t.Context(), client, selected.ID, groups.UpdateOpts{Name: "delta"}).Extract()
	require.NoError(t, err)
	want := selected
	want.Name = "delta"
	assert.Equal(t, withoutRevisionState(&want), withoutRevisionState(renamed))
	assert.Equal(t, []groups.SecGroup{otherAlpha, bravo, *renamed, zulu}, list(opts))
	assert.Equal(t, []groups.SecGroup{zulu, *renamed, bravo, otherAlpha}, list(descending))
	currentPort, err := ports.Get(t.Context(), client, port.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, port, currentPort)
	_, err = networks.Get(t.Context(), client, network.ID).Extract()
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusServiceUnavailable), "%v", err)
	recovered, err := networks.Get(t.Context(), client, network.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, parent, recovered)
	for _, expected := range []groups.SecGroup{otherAlpha, bravo, zulu, *renamed} {
		current, err := groups.Get(t.Context(), client, expected.ID).Extract()
		require.NoError(t, err)
		assert.Equal(t, &expected, current)
	}
}
