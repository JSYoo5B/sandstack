package server_test

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/ports"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/pecan_wsgi/hooks/policy_enforcement.py#L71-L146
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/policy.py#L331-L450
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/conf/policies/subnet.py
func TestNetworkSharedParentCreateRefusalsWire(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	owner := authenticate(t, instance)
	other := authenticateSecond(t, instance)
	otherProject := tokenProjectID(t, other)
	service := imagePolicyToken(t, instance, otherProject, "service")
	reader := imagePolicyToken(t, instance, otherProject, "reader")
	private := createPolicyNetworkResource(t, instance, networksPath, `{"network":{}}`, owner.Token())
	missing := "00000000-0000-4000-8000-00000000dead"
	network := createPolicyNetworkResource(t, instance, networksPath, `{"network":{}}`, owner.Token())
	createPolicyNetworkResource(t, instance, networkPath+"/v2.0/rbac-policies", fmt.Sprintf(
		`{"rbac_policy":{"object_type":"network","object_id":%q,"action":"access_as_shared",`+
			`"target_tenant":%q}}`, network, otherProject), owner.Token())
	subnet := func(networkID string) string {
		return fmt.Sprintf(`{"subnet":{"network_id":%q,"cidr":"10.7.0.0/24","ip_version":4}}`, networkID)
	}
	refused := neutronPolicyRefusal("rule:create_subnet")
	port := func(networkID string) string { return fmt.Sprintf(`{"port":{"network_id":%q}}`, networkID) }
	absent := func(networkID string) string {
		return neutronErrorBody("NetworkNotFound", "Network "+networkID+" could not be found.")
	}

	for _, test := range []struct {
		name, path, body, token, expected string
		status                            int
	}{
		{"member subnet on shared network", networkPolicySubnetsPath, subnet(network), other.Token(),
			refused, http.StatusForbidden},
		{"service subnet on shared network", networkPolicySubnetsPath, subnet(network), service,
			refused, http.StatusForbidden},
		{"member subnet on external network", networkPolicySubnetsPath, subnet(externalNetworkID), other.Token(),
			refused, http.StatusForbidden},
		{"member subnet on private network", networkPolicySubnetsPath, subnet(private), other.Token(),
			refused, http.StatusForbidden},
		{"member subnet on missing network", networkPolicySubnetsPath, subnet(missing), other.Token(),
			absent(missing), http.StatusNotFound},
		{"reader subnet on missing network", networkPolicySubnetsPath, subnet(missing), reader,
			refused, http.StatusForbidden},
		{"member port on external network", portsPath, port(externalNetworkID), other.Token(),
			neutronPolicyRefusal("rule:create_port"), http.StatusForbidden},
		{"member port on private network", portsPath, port(private), other.Token(),
			absent(private), http.StatusNotFound},
	} {
		t.Run(test.name, func(t *testing.T) {
			status, body := networkPolicySend(t, instance, http.MethodPost, test.path, test.body, test.token)

			assert.Equal(t, test.status, status)
			assert.JSONEq(t, test.expected, string(body))
		})
	}
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/db_base_plugin_v2.py#L115-L141
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/l3_db.py#L1361-L1375
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/conf/policies/port.py
func TestNetworkOwnerActsOnAnotherProjectPortWire(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	owner := authenticate(t, instance)
	other := authenticateSecond(t, instance)
	otherProject := tokenProjectID(t, other)
	reader := imagePolicyToken(t, instance, tokenProjectID(t, owner), "reader")
	network := createPolicyNetworkResource(t, instance, networksPath, `{"network":{}}`, owner.Token())
	subnet := createPolicyNetworkResource(t, instance, networkPolicySubnetsPath, fmt.Sprintf(
		`{"subnet":{"network_id":%q,"cidr":"10.1.0.0/24","ip_version":4}}`, network), owner.Token())
	createPolicyNetworkResource(t, instance, networkPath+"/v2.0/rbac-policies", fmt.Sprintf(
		`{"rbac_policy":{"object_type":"network","object_id":%q,"action":"access_as_shared",`+
			`"target_tenant":%q}}`, network, otherProject), owner.Token())
	router := createPolicyNetworkResource(t, instance, routersPath, fmt.Sprintf(
		`{"router":{"external_gateway_info":{"network_id":%q}}}`, externalNetworkID), owner.Token())
	status, body := networkPolicySend(t, instance, http.MethodPut, routersPath+"/"+router+"/add_router_interface",
		fmt.Sprintf(`{"subnet_id":%q}`, subnet), owner.Token())
	require.Equal(t, http.StatusOK, status, "%s", body)
	port := createPolicyNetworkResource(t, instance, portsPath,
		fmt.Sprintf(`{"port":{"network_id":%q}}`, network), other.Token())
	portURL := portsPath + "/" + port
	adminSubnet := createPolicyNetworkResource(t, instance, networkPolicySubnetsPath, fmt.Sprintf(
		`{"subnet":{"network_id":%q,"cidr":"10.2.0.0/24","ip_version":4}}`, network),
		issueAdminToken(t, instance, "").ID)
	subnetStatus, renamed := networkPolicySend(t, instance, http.MethodPut,
		networkPolicySubnetsPath+"/"+adminSubnet, `{"subnet":{"name":"x"}}`, owner.Token())

	showStatus, shown := networkPolicySend(t, instance, http.MethodGet, portURL, "", reader)
	_, listed := networkPolicySend(t, instance, http.MethodGet, portsPath+"?limit=10", "", owner.Token())
	updateStatus, updated := networkPolicySend(t, instance, http.MethodPut, portURL,
		`{"port":{"name":"x"}}`, owner.Token())
	readerStatus, readerBody := networkPolicySend(t, instance, http.MethodDelete, portURL, "", reader)
	floatingStatus, floating := networkPolicySend(t, instance, http.MethodPost, floatingIPsPath, fmt.Sprintf(
		`{"floatingip":{"floating_network_id":%q,"port_id":%q}}`, externalNetworkID, port), owner.Token())
	deleteStatus, deleted := networkPolicySend(t, instance, http.MethodDelete, portURL, "", owner.Token())

	assert.Equal(t, http.StatusNotFound, subnetStatus)
	assert.JSONEq(t, neutronErrorBody("SubnetNotFound", "Subnet "+adminSubnet+" could not be found."), string(renamed))
	assert.Equal(t, http.StatusOK, showStatus, "%s", shown)
	assert.Contains(t, listedIDs(t, listed, "ports"), port)
	assert.Equal(t, http.StatusForbidden, updateStatus)
	assert.JSONEq(t, neutronPolicyRefusal("rule:update_port"), string(updated))
	assert.Equal(t, http.StatusForbidden, readerStatus)
	assert.JSONEq(t, neutronPolicyRefusal("rule:delete_port"), string(readerBody))
	assert.Equal(t, http.StatusBadRequest, floatingStatus)
	assert.JSONEq(t, neutronErrorBody("BadRequest", "Bad floatingip request: Cannot process floating IP "+
		"association with Port "+port+", since that port is owned by a different project."), string(floating))
	assert.Equal(t, http.StatusNoContent, deleteStatus, "%s", deleted)
}

func TestGophercloudNetworkOwnerListsAndDeletesAnotherProjectPort(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	owner := authenticate(t, instance)
	other := authenticateSecond(t, instance)
	network := createPolicyNetworkResource(t, instance, networksPath, `{"network":{}}`, owner.Token())
	createPolicyNetworkResource(t, instance, networkPath+"/v2.0/rbac-policies", fmt.Sprintf(
		`{"rbac_policy":{"object_type":"network","object_id":%q,"action":"access_as_shared",`+
			`"target_tenant":%q}}`, network, tokenProjectID(t, other)), owner.Token())
	port := createPolicyNetworkResource(t, instance, portsPath,
		fmt.Sprintf(`{"port":{"network_id":%q}}`, network), other.Token())
	client, err := openstack.NewNetworkV2(owner, gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)

	pages, err := ports.List(client, ports.ListOpts{NetworkID: network}).AllPages(t.Context())
	require.NoError(t, err)
	listed, err := ports.ExtractPorts(pages)
	require.NoError(t, err)
	err = ports.Delete(t.Context(), client, port).ExtractErr()

	require.NoError(t, err)
	require.Len(t, listed, 1)
	assert.Equal(t, tokenProjectID(t, other), listed[0].ProjectID)
}
