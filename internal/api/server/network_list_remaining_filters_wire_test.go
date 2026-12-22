package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/subnetpools"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func (w neutronWire) listedIDs(path, key string) []string {
	w.t.Helper()
	status, body := w.call(http.MethodGet, path, "")
	require.Equal(w.t, http.StatusOK, status, "%s", body)
	var response map[string]json.RawMessage
	require.NoError(w.t, json.Unmarshal(body, &response))
	var items []struct{ ID string }
	require.NoError(w.t, json.Unmarshal(response[key], &items))
	ids := []string{}
	for _, item := range items {
		ids = append(ids, item.ID)
	}
	return ids
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/objects/subnet.py#L198-L256
func TestNeutronSubnetsFilterByNetworkSharingWire(t *testing.T) {
	instance := startServer(t, "")
	member := authenticate(t, instance).Token()
	admin := issueAdminToken(t, instance, "").ID
	create := func(network, cidr, token string) string {
		networkID := createPolicyNetworkResource(t, instance, networksPath, network, token)
		return createPolicyNetworkResource(t, instance, subnetsPath,
			`{"subnet":{"network_id":"`+networkID+`","ip_version":4,"cidr":"`+cidr+`"}}`, token)
	}
	private := create(`{"network":{"name":"private"}}`, "10.1.0.0/24", member)
	shared := create(`{"network":{"name":"open","shared":true}}`, "10.2.0.0/24", admin)
	list := func(query string) string {
		status, body := networkPolicySend(t, instance, http.MethodGet, subnetsPath+query+"&fields=id", "", member)
		require.Equal(t, http.StatusOK, status, "%s", body)
		return string(body)
	}

	sharedList := list("?shared=True")
	privateList := list("?shared=false")

	assert.JSONEq(t, `{"subnets":[{"id":"`+shared+`"}]}`, sharedList)
	assert.Contains(t, privateList, private)
	assert.Contains(t, privateList, externalSubnetID)
	assert.NotContains(t, privateList, shared)
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/securitygroups_db.py
func TestNeutronSecurityGroupRulesAcceptDefaultGroupFilterWire(t *testing.T) {
	wire := newNeutronWire(t)
	const rules = "/network/v2.0/security-group-rules"

	all := wire.listedIDs(rules, "security_group_rules")
	filtered := wire.listedIDs(rules+"?belongs_to_default_sg=false", "security_group_rules")
	invalid := wire.neutronError(http.MethodGet, rules+"?belongs_to_default_sg=maybe", "", http.StatusBadRequest)

	assert.Equal(t, all, filtered)
	assert.Equal(t, "InvalidInput", invalid["type"])
}

func TestGophercloudFiltersSubnetPoolsByPrefixLimits(t *testing.T) {
	instance := startServer(t, "")
	client, err := openstack.NewNetworkV2(authenticate(t, instance), gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	ctx := t.Context()
	create := func(name, prefix string, length, quota int) string {
		pool, err := subnetpools.Create(ctx, client, subnetpools.CreateOpts{
			Name: name, Prefixes: []string{prefix}, DefaultQuota: quota,
			MinPrefixLen: length, DefaultPrefixLen: length + 1, MaxPrefixLen: length + 2,
		}).Extract()
		require.NoError(t, err)
		return pool.ID
	}
	first := create("first", "10.10.0.0/16", 20, 3)
	create("second", "10.20.0.0/16", 24, 5)

	for name, options := range map[string]subnetpools.ListOpts{
		"default_quota":     {DefaultQuota: 3},
		"default_prefixlen": {DefaultPrefixLen: 21},
		"min_prefixlen":     {MinPrefixLen: 20},
		"max_prefixlen":     {MaxPrefixLen: 22},
	} {
		page, err := subnetpools.List(client, options).AllPages(ctx)
		require.NoError(t, err, name)
		pools, err := subnetpools.ExtractSubnetPools(page)
		require.NoError(t, err, name)
		require.Len(t, pools, 1, name)
		assert.Equal(t, first, pools[0].ID, name)
	}
}
