package server_test

import (
	"context"
	"net/http"
	"sort"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/security/groups"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/security/rules"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/networks"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/ports"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/subnets"
	"github.com/gophercloud/gophercloud/v2/pagination"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron/blob/67bc7d90880916d27afca40ac976fd6435888fdf/neutron/db/securitygroups_db.py#L1045-L1083
func TestGophercloudPagesOwnedSecurityRulesAndDeletesSelectedRule(t *testing.T) {
	instance := startServer(t, "")
	client, err := openstack.NewNetworkV2(authenticate(t, instance), gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	group, err := groups.Create(t.Context(), client, groups.CreateOpts{
		Name: "rule page binding", Description: "preserved group metadata",
	}).Extract()
	require.NoError(t, err)
	require.Len(t, group.Rules, 2)
	var candidates []rules.SecGroupRule
	for _, port := range []int{22, 80, 443} {
		created, err := rules.Create(t.Context(), client, rules.CreateOpts{
			SecGroupID: group.ID, Direction: rules.DirIngress, EtherType: rules.EtherType4,
			Protocol: rules.ProtocolTCP, PortRangeMin: port, PortRangeMax: port,
			RemoteIPPrefix: "192.0.2.0/24", Description: "preserved paged rule",
		}).Extract()
		require.NoError(t, err)
		current, err := rules.Get(t.Context(), client, created.ID).Extract()
		require.NoError(t, err)
		candidates = append(candidates, *current)
	}
	sort.Slice(candidates, func(i, j int) bool { return candidates[i].ID < candidates[j].ID })
	opts := rules.ListOpts{SecGroupID: group.ID, Direction: "ingress", Protocol: "tcp", Limit: 1}
	list := func(options rules.ListOpts) []rules.SecGroupRule {
		t.Helper()
		pages, err := rules.List(client, options).AllPages(t.Context())
		require.NoError(t, err)
		found, err := rules.ExtractRules(pages)
		require.NoError(t, err)
		var flags struct {
			Rules []struct {
				BelongsToDefault *bool `json:"belongs_to_default_sg"`
			} `json:"security_group_rules"`
		}
		require.NoError(t, pages.(rules.SecGroupRulePage).ExtractInto(&flags))
		for _, flag := range flags.Rules {
			require.NotNil(t, flag.BelongsToDefault)
			assert.False(t, *flag.BelongsToDefault)
		}
		return found
	}
	assert.Equal(t, candidates, list(opts))
	marked := opts
	marked.Marker = candidates[0].ID
	assert.Equal(t, candidates[1:], list(marked))
	marked.Marker = missingNetworkMarker
	assert.Equal(t, candidates, list(marked))
	network, err := networks.Create(t.Context(), client, networks.CreateOpts{Name: "rule page network"}).Extract()
	require.NoError(t, err)
	subnet, err := subnets.Create(t.Context(), client, subnets.CreateOpts{
		NetworkID: network.ID, CIDR: "10.97.0.0/24", IPVersion: gophercloud.IPv4,
	}).Extract()
	require.NoError(t, err)
	parentNetwork, err := networks.Get(t.Context(), client, network.ID).Extract()
	require.NoError(t, err)
	status, _, body := request(t, instance, http.MethodPut,
		"/_sandstack/network/networks/"+network.ID+"/unavailable-detail", "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	assigned := []string{group.ID}
	createdPort, err := ports.Create(t.Context(), client, ports.CreateOpts{
		NetworkID: network.ID, Name: "paged rule group port", SecurityGroups: &assigned,
		FixedIPs: []ports.IP{{SubnetID: subnet.ID}},
	}).Extract()
	require.NoError(t, err)
	port, err := ports.Get(t.Context(), client, createdPort.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, assigned, port.SecurityGroups)
	parentGroup, err := groups.Get(t.Context(), client, group.ID).Extract()
	require.NoError(t, err)
	require.Len(t, parentGroup.Rules, 5)
	var selected rules.SecGroupRule
	callbacks := 0
	err = rules.List(client, opts).EachPage(t.Context(), func(_ context.Context, page pagination.Page) (bool, error) {
		callbacks++
		found, err := rules.ExtractRules(page)
		require.NoError(t, err)
		require.Len(t, found, 1)
		selected = found[0]
		assert.Equal(t, candidates[0], selected)
		return false, nil
	})
	require.NoError(t, err)
	assert.Equal(t, 1, callbacks)
	require.NotEmpty(t, selected.ID)
	require.NoError(t, rules.Delete(t.Context(), client, selected.ID).ExtractErr())
	_, err = rules.Get(t.Context(), client, selected.ID).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
	assert.Equal(t, candidates[1:], list(opts))
	marked.Marker = selected.ID
	assert.Equal(t, candidates[1:], list(marked))
	wantGroup := *parentGroup
	wantGroup.Rules = nil
	for _, rule := range parentGroup.Rules {
		if rule.ID != selected.ID {
			wantGroup.Rules = append(wantGroup.Rules, rule)
		}
	}
	currentGroup, err := groups.Get(t.Context(), client, group.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, withoutRevisionState(&wantGroup), withoutRevisionState(currentGroup))
	currentPort, err := ports.Get(t.Context(), client, port.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, port, currentPort)
	_, err = networks.Get(t.Context(), client, network.ID).Extract()
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusServiceUnavailable), "%v", err)
	recovered, err := networks.Get(t.Context(), client, network.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, parentNetwork, recovered)
	for _, expected := range candidates[1:] {
		current, err := rules.Get(t.Context(), client, expected.ID).Extract()
		require.NoError(t, err)
		assert.Equal(t, &expected, current)
	}
}
