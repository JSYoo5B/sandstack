package server_test

import (
	"net/http"
	"net/url"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/networks"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/subnets"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron-lib/blob/0798dc5c39d7d4642365e76c0df04f93043c3062/neutron_lib/api/converters.py#L205-L244
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/db/db_base_plugin_common.py#L317-L327
func TestSubnetAddressFiltersConvertWire(t *testing.T) {
	wire := newNeutronWire(t)
	network := wire.createNetwork("converted")["id"].(string)
	ipv4 := wire.createSubnet(network, "10.77.0.0/24")["id"].(string)
	ipv6 := wire.object(http.MethodPost, subnetsPath,
		`{"subnet":{"network_id":"`+network+`","ip_version":6,"cidr":"2001:db8:77::/64",`+
			`"gateway_ip":"2001:db8:77::1"}}`, http.StatusCreated, "subnet")["id"].(string)

	for _, test := range []struct {
		name, key, value string
		want             []string
	}{
		{"host bits", "cidr", "10.77.0.9/24", []string{ipv4}},
		{"netmask", "cidr", "10.77.0.0/255.255.255.0", []string{ipv4}},
		{"host mask", "cidr", "10.77.0.0/0.0.0.255", []string{ipv4}},
		{"expanded IPv6", "cidr", "2001:0DB8:0077:0::5/64", []string{ipv6}},
		{"other length", "cidr", "10.77.0.0/25", []string{}},
		{"no length", "cidr", "10.77.0.0", []string{}},
		{"expanded IPv6 gateway", "gateway_ip", "2001:0DB8:0077::0001", []string{ipv6}},
		{"IPv4 gateway", "gateway_ip", "10.77.0.1", []string{ipv4}},
		{"malformed gateway", "gateway_ip", "2001:db8:77", []string{}},
	} {
		t.Run(test.name, func(t *testing.T) {
			query := url.Values{"network_id": {network}, test.key: {test.value}}

			ids := wire.listedIDs(subnetsPath+"?"+query.Encode(), "subnets")

			assert.Equal(t, test.want, ids)
		})
	}
	for _, value := range []string{"", "invalid", "10.77.0.0/33", "10.77.0.0/", "10.77.0/24", "10.77.0.0/255.0.255.0"} {
		status, body := wire.call(http.MethodGet, subnetsPath+"?"+url.Values{"cidr": {value}}.Encode(), "")

		assert.Equal(t, http.StatusBadRequest, status, value)
		assert.JSONEq(t, neutronError("InvalidInput",
			"Invalid input for operation: "+value+" is not in a CIDR format."), string(body), value)
	}
}

func TestGophercloudFiltersSubnetsByCIDRWithHostBits(t *testing.T) {
	client, err := openstack.NewNetworkV2(
		authenticate(t, startServer(t, "")), gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	network, err := networks.Create(t.Context(), client, networks.CreateOpts{}).Extract()
	require.NoError(t, err)
	subnet, err := subnets.Create(t.Context(), client, subnets.CreateOpts{
		NetworkID: network.ID, CIDR: "10.77.0.0/24", IPVersion: gophercloud.IPv4,
	}).Extract()
	require.NoError(t, err)

	pages, err := subnets.List(client, subnets.ListOpts{CIDR: "10.77.0.9/24"}).AllPages(t.Context())
	require.NoError(t, err)
	listed, err := subnets.ExtractSubnets(pages)

	require.NoError(t, err)
	assert.Equal(t, []subnets.Subnet{*subnet}, listed)
}

// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/api/api_common.py#L102-L123
func TestFilterConversionPrecedesInvalidFilterWire(t *testing.T) {
	wire := newNeutronWire(t)
	network := wire.createNetwork("ordered")["id"].(string)
	subnet := wire.createSubnet(network, "10.77.0.0/24")["id"].(string)
	integer := func(value string) string {
		return "Invalid input for operation: '" + value + "' is not an integer."
	}
	boolean := func(value string) string {
		return "Invalid input for operation: '" + value + "' cannot be converted to boolean."
	}

	for _, test := range []struct{ path, message string }{
		{"networks?unknown=1&mtu=big", integer("big")},
		{"networks?mtu=big&shared=maybe", integer("big")},
		{"networks?shared=maybe&mtu=big", boolean("maybe")},
		{"subnets?unknown=1&ip_version=four", integer("four")},
		{"ports?unknown=1&admin_state_up=maybe", boolean("maybe")},
		{"ports?unknown=1&fixed_ips=subnet", "Invalid input for operation: 'subnet' is not of the form <key>=[value]."},
		{"subnetpools?unknown=1&default_quota=many", integer("many")},
		{"address-scopes?unknown=1&ip_version=four", integer("four")},
		{"networks/" + network + "?unknown=1&vlan_transparent=maybe", boolean("maybe")},
		{"networks/" + network + "?admin_state_up=", boolean("")},
		{"subnets/" + subnet + "?router:external=maybe", boolean("maybe")},
		{"subnets/" + subnet + "?cidr=invalid", "Invalid input for operation: invalid is not in a CIDR format."},
	} {
		status, body := wire.call(http.MethodGet, networkPath+"/v2.0/"+test.path, "")

		assert.Equal(t, http.StatusBadRequest, status, test.path)
		assert.JSONEq(t, neutronError("InvalidInput", test.message), string(body), test.path)
	}
}

// https://github.com/openstack/neutron-lib/blob/0798dc5c39d7d4642365e76c0df04f93043c3062/neutron_lib/api/definitions/subnetpool.py#L68-L72
// https://github.com/openstack/neutron-lib/blob/0798dc5c39d7d4642365e76c0df04f93043c3062/neutron_lib/db/model_query.py#L253-L288
func TestPoolAndScopeFiltersConvertWire(t *testing.T) {
	wire := newNeutronWire(t)
	clearNetworkDefaults(t, wire.instance)
	pool := wire.object(http.MethodPost, networkPath+"/v2.0/subnetpools",
		`{"subnetpool":{"name":"pool","prefixes":["10.64.0.0/16"],"default_quota":10}}`,
		http.StatusCreated, "subnetpool")["id"].(string)
	scope := wire.object(http.MethodPost, networkPath+"/v2.0/address-scopes",
		`{"address_scope":{"name":"scope","ip_version":4}}`,
		http.StatusCreated, "address_scope")["id"].(string)

	for _, test := range []struct {
		path, key string
		want      []string
	}{
		{"subnetpools?ip_version=4", "subnetpools", []string{pool}},
		{"subnetpools?ip_version=four", "subnetpools", []string{}},
		{"subnetpools?ip_version=", "subnetpools", []string{}},
		{"subnetpools?default_quota=1_0", "subnetpools", []string{pool}},
		{"subnetpools?default_quota=99999999999999999999", "subnetpools", []string{}},
		{"subnetpools?shared=false&shared=true", "subnetpools", []string{pool}},
		{"subnetpools?shared=true&shared=false", "subnetpools", []string{}},
		{"address-scopes?ip_version=%204%20", "address_scopes", []string{scope}},
		{"address-scopes?ip_version=%2B4", "address_scopes", []string{scope}},
		{"address-scopes?shared=false&shared=true", "address_scopes", []string{scope}},
		{"address-scopes?shared=true&shared=false", "address_scopes", []string{}},
	} {
		assert.Equal(t, test.want, wire.listedIDs(networkPath+"/v2.0/"+test.path, test.key), test.path)
	}
}

// https://github.com/openstack/neutron-lib/blob/0798dc5c39d7d4642365e76c0df04f93043c3062/neutron_lib/db/utils.py#L32-L59
func TestPoolAndScopeListsRefuseSharedSortWire(t *testing.T) {
	wire := newNeutronWire(t)
	for collection, table := range map[string]string{
		"subnetpools": "subnetpools", "address-scopes": "address_scopes",
	} {
		status, body := wire.call(http.MethodGet,
			networkPath+"/v2.0/"+collection+"?sort_key=shared&sort_dir=asc", "")

		assert.Equal(t, http.StatusBadRequest, status, collection)
		assert.JSONEq(t, neutronError("BadRequest",
			"Bad "+table+" request: 'shared' is an invalid attribute for sort key."), string(body), collection)
	}
}
