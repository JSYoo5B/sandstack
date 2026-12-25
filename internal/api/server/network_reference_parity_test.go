package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type neutronWire struct {
	t        *testing.T
	instance *httptest.Server
	call     func(method, path, body string) (int, []byte)
}

func newNeutronWire(t *testing.T) neutronWire {
	t.Helper()
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	auth := map[string]string{"X-Auth-Token": provider.Token()}
	return neutronWire{t: t, instance: instance, call: func(method, path, body string) (int, []byte) {
		t.Helper()
		status, _, response := request(t, instance, method, path, body, auth)
		return status, response
	}}
}

func (w neutronWire) object(method, path, body string, status int, key string) map[string]any {
	w.t.Helper()
	got, response := w.call(method, path, body)
	require.Equal(w.t, status, got, "%s", response)
	var decoded map[string]map[string]any
	require.NoError(w.t, json.Unmarshal(response, &decoded))
	require.Contains(w.t, decoded, key)
	return decoded[key]
}

func (w neutronWire) neutronError(method, path, body string, status int) map[string]any {
	w.t.Helper()
	return w.object(method, path, body, status, "NeutronError")
}

func (w neutronWire) createNetwork(name string) map[string]any {
	w.t.Helper()
	return w.object(http.MethodPost, networksPath, fmt.Sprintf(`{"network":{"name":%q}}`, name),
		http.StatusCreated, "network")
}

func (w neutronWire) createSubnet(networkID, cidr string) map[string]any {
	w.t.Helper()
	return w.object(http.MethodPost, subnetsPath,
		fmt.Sprintf(`{"subnet":{"network_id":%q,"cidr":%q,"ip_version":4}}`, networkID, cidr),
		http.StatusCreated, "subnet")
}

func TestNeutronNetworkReportsReferenceAttributes(t *testing.T) {
	wire := newNeutronWire(t)

	created := wire.createNetwork("reference-network")
	networkPath := networksPath + "/" + created["id"].(string)
	shown := wire.object(http.MethodGet, networkPath, "", http.StatusOK, "network")

	for _, body := range []map[string]any{created, shown} {
		assert.Equal(t, 1442.0, body["mtu"])
		assert.Nil(t, body["ipv4_address_scope"])
		assert.Nil(t, body["ipv6_address_scope"])
		assert.Equal(t, false, body["qinq"])
		assert.Equal(t, false, body["vlan_transparent"])
		assert.Equal(t, 1.0, body["revision_number"])
		assert.Equal(t, []any{}, body["availability_zones"])
		assert.Equal(t, body["created_at"], body["updated_at"])
		assert.Regexp(t, standardTimestamp, body["created_at"])
	}
	assert.Equal(t, false, created["is_default"])
	assert.NotContains(t, shown, "is_default")
}

func TestNeutronNetworkAdministrativelyDownStaysActive(t *testing.T) {
	wire := newNeutronWire(t)
	created := wire.createNetwork("reference-admin-down")

	updated := wire.object(http.MethodPut, networksPath+"/"+created["id"].(string),
		`{"network":{"admin_state_up":false}}`, http.StatusOK, "network")

	assert.Equal(t, false, updated["admin_state_up"])
	assert.Equal(t, "ACTIVE", updated["status"])
	assert.Equal(t, 2.0, updated["revision_number"])
}

func TestNeutronRevisionNumbersFollowReferenceSequence(t *testing.T) {
	wire := newNeutronWire(t)
	network := wire.createNetwork("reference-revisions")
	networkID := network["id"].(string)
	networkPath := networksPath + "/" + networkID
	revision := func() float64 {
		t.Helper()
		return wire.object(http.MethodGet, networkPath, "", http.StatusOK, "network")["revision_number"].(float64)
	}

	subnet := wire.createSubnet(networkID, "10.91.0.0/24")
	afterSubnet := revision()
	unchanged := wire.object(http.MethodPut, networkPath, `{"network":{"name":"reference-revisions"}}`,
		http.StatusOK, "network")
	port := wire.object(http.MethodPost, portsPath,
		fmt.Sprintf(`{"port":{"network_id":%q,"name":"reference-port"}}`, networkID), http.StatusCreated, "port")
	afterPort := revision()
	renamedPort := wire.object(http.MethodPut, portsPath+"/"+port["id"].(string),
		`{"port":{"name":"reference-port-renamed"}}`, http.StatusOK, "port")
	wire.object(http.MethodPut, subnetsPath+"/"+subnet["id"].(string), `{"subnet":{"name":"renamed"}}`,
		http.StatusOK, "subnet")
	afterSubnetUpdate := revision()

	assert.Equal(t, 0.0, subnet["revision_number"])
	assert.Equal(t, 2.0, afterSubnet)
	assert.Equal(t, 2.0, unchanged["revision_number"])
	assert.Equal(t, 1.0, port["revision_number"])
	assert.Equal(t, 2.0, afterPort)
	assert.Equal(t, 2.0, renamedPort["revision_number"])
	assert.Equal(t, 3.0, afterSubnetUpdate)
}

func TestNeutronSubnetAndPortReportReferenceAttributes(t *testing.T) {
	wire := newNeutronWire(t)
	network := wire.createNetwork("reference-subnet")
	networkID := network["id"].(string)

	subnet := wire.createSubnet(networkID, "10.92.0.0/24")
	port := wire.object(http.MethodPost, portsPath, fmt.Sprintf(`{"port":{"network_id":%q}}`, networkID),
		http.StatusCreated, "port")

	assert.Nil(t, subnet["ipv6_address_mode"])
	assert.Nil(t, subnet["ipv6_ra_mode"])
	assert.Nil(t, subnet["subnetpool_id"])
	assert.Equal(t, false, subnet["router:external"])
	assert.Equal(t, []any{}, subnet["service_types"])
	assert.Regexp(t, standardTimestamp, subnet["created_at"])
	assert.Equal(t, "normal", port["binding:vnic_type"])
	assert.Equal(t, []any{}, port["extra_dhcp_opts"])
	assert.Regexp(t, standardTimestamp, port["updated_at"])
	external := wire.object(http.MethodGet, subnetsPath+"/"+externalSubnetID, "", http.StatusOK, "subnet")
	assert.Equal(t, true, external["router:external"])
}

func TestNeutronRouterReportsReferenceAttributesAndInterfaceBody(t *testing.T) {
	wire := newNeutronWire(t)
	network := wire.createNetwork("reference-router-network")
	subnet := wire.createSubnet(network["id"].(string), "10.93.0.0/24")

	router := wire.object(http.MethodPost, routersPath, `{"router":{"name":"reference-router"}}`,
		http.StatusCreated, "router")
	routerPath := routersPath + "/" + router["id"].(string)
	status, body := wire.call(http.MethodPut, routerPath+"/add_router_interface",
		fmt.Sprintf(`{"subnet_id":%q}`, subnet["id"]))
	require.Equal(t, http.StatusOK, status, "%s", body)
	var added map[string]any
	require.NoError(t, json.Unmarshal(body, &added))
	interfacePort := wire.object(http.MethodGet, portsPath+"/"+added["port_id"].(string), "", http.StatusOK, "port")
	shown := wire.object(http.MethodGet, routerPath, "", http.StatusOK, "router")

	assert.Equal(t, 1.0, router["revision_number"])
	assert.Equal(t, false, router["enable_default_route_bfd"])
	assert.Equal(t, false, router["enable_default_route_ecmp"])
	assert.Equal(t, true, router["enable_snat"])
	assert.Equal(t, []any{}, router["external_gateways"])
	assert.Contains(t, router, "flavor_id")
	assert.Nil(t, router["flavor_id"])
	assert.ElementsMatch(t,
		[]string{"id", "network_id", "port_id", "project_id", "subnet_id", "subnet_ids"}, keys(added))
	assert.Equal(t, "ACTIVE", interfacePort["status"])
	assert.Equal(t, 2.0, interfacePort["revision_number"])
	assert.Equal(t, 2.0, shown["revision_number"])
}

func TestNeutronSecurityGroupEmbedsReferenceRuleShape(t *testing.T) {
	wire := newNeutronWire(t)

	group := wire.object(http.MethodPost, securityGroupsPath, `{"security_group":{"name":"reference-group"}}`,
		http.StatusCreated, "security_group")
	groupID := group["id"].(string)
	for _, port := range []int{22, 80, 443} {
		wire.object(http.MethodPost, securityGroupRulesPath, fmt.Sprintf(
			`{"security_group_rule":{"security_group_id":%q,"direction":"ingress","ethertype":"IPv4",`+
				`"protocol":"tcp","port_range_min":%d,"port_range_max":%d}}`, groupID, port, port),
			http.StatusCreated, "security_group_rule")
	}
	shown := wire.object(http.MethodGet, securityGroupsPath+"/"+groupID, "", http.StatusOK, "security_group")
	status, body := wire.call(http.MethodGet, securityGroupsPath+"?name=reference-group", "")
	require.Equal(t, http.StatusOK, status, "%s", body)
	var listed struct {
		Groups []map[string]any `json:"security_groups"`
	}
	require.NoError(t, json.Unmarshal(body, &listed))
	require.Len(t, listed.Groups, 1)

	assert.Equal(t, 1.0, group["revision_number"])
	assert.Equal(t, 4.0, shown["revision_number"])
	rules := shown["security_group_rules"].([]any)
	require.Len(t, rules, 5)
	ids := make([]string, len(rules))
	for i, item := range rules {
		rule := item.(map[string]any)
		ids[i] = rule["id"].(string)
		assert.IsType(t, 0.0, rule["standard_attr_id"])
		assert.Equal(t, []any{}, rule["tags"])
		assert.Equal(t, 0.0, rule["revision_number"])
		assert.Equal(t, false, rule["belongs_to_default_sg"])
		if rule["direction"] == "egress" {
			assert.Nil(t, rule["description"])
		} else {
			assert.Equal(t, "", rule["description"])
		}
	}
	assert.True(t, slices.IsSorted(ids))
	for _, item := range listed.Groups[0]["security_group_rules"].([]any) {
		rule := item.(map[string]any)
		assert.Contains(t, rule, "belongs_to_default_sg")
		assert.Nil(t, rule["belongs_to_default_sg"])
	}
	standalone := wire.object(http.MethodGet, securityGroupRulesPath+"/"+ids[0], "", http.StatusOK,
		"security_group_rule")
	assert.NotContains(t, standalone, "standard_attr_id")
	assert.NotContains(t, standalone, "tags")
}

func TestNeutronErrorsUseReferenceMessages(t *testing.T) {
	wire := newNeutronWire(t)
	network := wire.createNetwork("reference-errors")
	networkID := network["id"].(string)
	subnet := wire.createSubnet(networkID, "192.0.2.0/24")
	subnetID := subnet["id"].(string)
	port := wire.object(http.MethodPost, portsPath, fmt.Sprintf(
		`{"port":{"network_id":%q,"fixed_ips":[{"subnet_id":%q,"ip_address":"192.0.2.20"}]}}`, networkID, subnetID),
		http.StatusCreated, "port")
	group := wire.object(http.MethodPost, securityGroupsPath, `{"security_group":{"name":"reference-errors"}}`,
		http.StatusCreated, "security_group")
	ruleBody := fmt.Sprintf(`{"security_group_rule":{"security_group_id":%q,"direction":"ingress",`+
		`"ethertype":"IPv4","protocol":"tcp","port_range_min":22,"port_range_max":22}}`, group["id"])
	rule := wire.object(http.MethodPost, securityGroupRulesPath, ruleBody, http.StatusCreated, "security_group_rule")
	const missing = "00000000-0000-0000-0000-000000000000"

	for _, tc := range []struct {
		name, method, path, body string
		status                   int
		message                  string
	}{
		{
			"router not found", http.MethodGet, routersPath + "/" + missing, "", http.StatusNotFound,
			"Router " + missing + " could not be found",
		},
		{
			"security group not found", http.MethodGet, securityGroupsPath + "/" + missing, "", http.StatusNotFound,
			"Security group " + missing + " does not exist",
		},
		{
			"security group rule not found", http.MethodGet, securityGroupRulesPath + "/" + missing, "",
			http.StatusNotFound, "Security group rule " + missing + " does not exist",
		},
		{
			"duplicate security group rule", http.MethodPost, securityGroupRulesPath, ruleBody, http.StatusConflict,
			fmt.Sprintf("Security group rule already exists. Rule id is %s.", rule["id"]),
		},
		{
			"invalid cidr", http.MethodPost, subnetsPath,
			fmt.Sprintf(`{"subnet":{"network_id":%q,"cidr":"192.0.2.0/33","ip_version":4}}`, networkID),
			http.StatusBadRequest, "Invalid input for operation: 192.0.2.0/33 is not in a CIDR format.",
		},
		{
			"overlapping cidr", http.MethodPost, subnetsPath,
			fmt.Sprintf(`{"subnet":{"network_id":%q,"cidr":"192.0.2.128/25","ip_version":4}}`, networkID),
			http.StatusBadRequest, "Invalid input for operation: Requested subnet with cidr: 192.0.2.128/25 " +
				"for network: " + networkID + " overlaps with another subnet.",
		},
		{
			"allocated address", http.MethodPost, portsPath, fmt.Sprintf(
				`{"port":{"network_id":%q,"fixed_ips":[{"subnet_id":%q,"ip_address":"192.0.2.20"}]}}`,
				networkID, subnetID),
			http.StatusConflict, "IP address 192.0.2.20 already allocated in subnet " + subnetID,
		},
		{
			"subnet in use", http.MethodDelete, subnetsPath + "/" + subnetID, "", http.StatusConflict,
			"Unable to complete operation on subnet " + subnetID +
				": One or more ports have an IP allocation from this subnet.",
		},
		{
			"network in use", http.MethodDelete, networksPath + "/" + networkID, "", http.StatusConflict,
			"Unable to complete operation on network " + networkID + ". There are one or more ports still in " +
				"use on the network, id for these ports is: " + port["id"].(string) + ".",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fault := wire.neutronError(tc.method, tc.path, tc.body, tc.status)

			assert.Equal(t, tc.message, fault["message"])
		})
	}
}

func keys(values map[string]any) []string {
	names := make([]string, 0, len(values))
	for name := range values {
		names = append(names, name)
	}
	return names
}
