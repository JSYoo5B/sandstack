package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/api/api_common.py#L222-L254
func TestNeutronListsApplySeveralSortKeysWire(t *testing.T) {
	wire := newNeutronWire(t)
	for _, body := range []string{
		`{"address_scope":{"name":"a","ip_version":4}}`,
		`{"address_scope":{"name":"b","ip_version":6}}`,
		`{"address_scope":{"name":"c","ip_version":4}}`,
	} {
		wire.object(http.MethodPost, "/network/v2.0/address-scopes", body, http.StatusCreated, "address_scope")
	}

	status, body := wire.call(http.MethodGet,
		"/network/v2.0/address-scopes?sort_key=ip_version&sort_dir=desc&sort_key=name&sort_dir=desc", "")

	require.Equal(t, http.StatusOK, status, "%s", body)
	var response struct {
		Scopes []struct{ Name string } `json:"address_scopes"`
	}
	require.NoError(t, json.Unmarshal(body, &response))
	assert.Equal(t, []struct{ Name string }{{"b"}, {"c"}, {"a"}}, response.Scopes)
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/api/api_common.py#L222-L254
func TestNeutronListsRefuseInvalidSortPairsWire(t *testing.T) {
	wire := newNeutronWire(t)
	for _, test := range []struct{ path, message string }{
		{"subnetpools?sort_key=name", "The number of sort_keys and sort_dirs must be same"},
		{"rbac-policies?sort_key=id&sort_dir=asc", "['id'] is invalid attribute for sort_keys"},
		{"security-group-rules?sort_key=description&sort_dir=asc", "['description'] is invalid attribute for sort_keys"},
		{"trunks?sort_key=name&sort_dir=up", "['up'] is invalid value for sort_dirs, valid value is 'asc' and 'desc'"},
	} {
		status, body := wire.call(http.MethodGet, "/network/v2.0/"+test.path, "")

		assert.Equal(t, http.StatusBadRequest, status, test.path)
		assert.JSONEq(t, neutronError("HTTPBadRequest", test.message), string(body), test.path)
	}
}

// https://github.com/openstack/neutron-lib/tree/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/definitions
func TestNeutronListsAcceptExtensionSortKeysWire(t *testing.T) {
	wire := newNeutronWire(t)
	for _, path := range []string{
		"networks?sort_key=availability_zone_hints",
		"subnets?sort_key=ipv6_ra_mode",
		"subnets?sort_key=ipv6_address_mode",
		"ports?sort_key=ip_allocation",
		"routers?sort_key=status",
		"routers?sort_key=flavor_id",
		"address-scopes?sort_key=shared",
		"security-group-rules?sort_key=remote_address_group_id",
		"security-group-rules?sort_key=normalized_cidr",
		"network-ip-availabilities?sort_key=network_id",
	} {
		status, body := wire.call(http.MethodGet, "/network/v2.0/"+path+"&sort_dir=desc", "")

		assert.Equal(t, http.StatusOK, status, "%s: %s", path, body)
	}
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/api/api_common.py#L222-L254
func TestNeutronSortsNetworksByAvailabilityZoneHintsWire(t *testing.T) {
	wire := newNeutronWire(t)
	for _, body := range []string{
		`{"network":{"name":"hinted","availability_zone_hints":["nova"]}}`,
		`{"network":{"name":"plain"}}`,
	} {
		wire.object(http.MethodPost, "/network/v2.0/networks", body, http.StatusCreated, "network")
	}

	status, body := wire.call(http.MethodGet,
		"/network/v2.0/networks?name=hinted&name=plain&sort_key=availability_zone_hints&sort_dir=asc", "")

	require.Equal(t, http.StatusOK, status, "%s", body)
	var response struct{ Networks []struct{ Name string } }
	require.NoError(t, json.Unmarshal(body, &response))
	assert.Equal(t, []struct{ Name string }{{"hinted"}, {"plain"}}, response.Networks)
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/api/v2/resource_helper.py
func TestNeutronRefusesUnknownSortKeysOnComputedListsWire(t *testing.T) {
	wire := newNeutronWire(t)
	for _, path := range []string{"qos/rule-types", "network-ip-availabilities"} {
		status, body := wire.call(http.MethodGet, "/network/v2.0/"+path+"?sort_key=name&sort_dir=asc", "")

		assert.Equal(t, http.StatusBadRequest, status, path)
		assert.JSONEq(t, neutronError("HTTPBadRequest", "['name'] is invalid attribute for sort_keys"),
			string(body), path)
	}
}
