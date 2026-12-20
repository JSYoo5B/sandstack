package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/external"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/networks"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func networkField(t *testing.T, body []byte, resource, field string) any {
	t.Helper()
	var envelope map[string]map[string]any
	require.NoError(t, json.Unmarshal(body, &envelope), "%s", body)
	return envelope[resource][field]
}

// https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/definitions/external_net.py
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/external_net_db.py#L104-L154
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/conf/policies/network.py#L87-L98
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/policy.py#L122-L134
func TestNetworkExternalWritesWire(t *testing.T) {
	instance := startServer(t, "")
	owner := authenticate(t, instance)
	admin := issueAdminToken(t, instance, "").ID
	externalID := createPolicyNetworkResource(t, instance, networksPath,
		`{"network":{"name":"outside","router:external":"Yes"}}`, admin)
	subnetID := createPolicyNetworkResource(t, instance, networkPolicySubnetsPath,
		`{"subnet":{"network_id":"`+externalID+`","cidr":"198.51.100.0/24","ip_version":4}}`, admin)
	routerID := createPolicyNetworkResource(t, instance, routersPath,
		`{"router":{"external_gateway_info":{"network_id":"`+externalID+`"}}}`, admin)
	path := networksPath + "/" + externalID

	memberStatus, memberShow := networkPolicySend(t, instance, http.MethodGet, path, "", owner.Token())
	_, subnet := networkPolicySend(t, instance, http.MethodGet, networkPolicySubnetsPath+"/"+subnetID, "", admin)
	inUseStatus, inUse := networkPolicySend(t, instance, http.MethodPut, path,
		`{"network":{"router:external":false}}`, admin)
	clearStatus, cleared := networkPolicySend(t, instance, http.MethodPut, routersPath+"/"+routerID,
		`{"router":{"external_gateway_info":{}}}`, admin)
	require.Equal(t, http.StatusOK, clearStatus, "%s", cleared)
	internalStatus, internal := networkPolicySend(t, instance, http.MethodPut, path,
		`{"network":{"router:external":0}}`, admin)
	hiddenStatus, _ := networkPolicySend(t, instance, http.MethodGet, path, "", owner.Token())
	_, internalSubnet := networkPolicySend(t, instance, http.MethodGet,
		networkPolicySubnetsPath+"/"+subnetID, "", admin)

	assert.Equal(t, http.StatusOK, memberStatus, "%s", memberShow)
	assert.Equal(t, true, networkField(t, memberShow, "network", "router:external"))
	assert.Equal(t, false, networkField(t, memberShow, "network", "is_default"))
	assert.Equal(t, float64(1442), networkField(t, memberShow, "network", "mtu"))
	assert.Equal(t, true, networkField(t, subnet, "subnet", "router:external"))
	assert.Equal(t, http.StatusConflict, inUseStatus)
	assert.JSONEq(t, neutronErrorBody("ExternalNetworkInUse", "External network "+externalID+
		" cannot be updated to be made non-external, since it has existing gateway ports."), string(inUse))
	require.Equal(t, http.StatusOK, internalStatus, "%s", internal)
	assert.Equal(t, false, networkField(t, internal, "network", "router:external"))
	assert.Nil(t, networkField(t, internal, "network", "is_default"))
	assert.Equal(t, http.StatusNotFound, hiddenStatus)
	assert.Equal(t, false, networkField(t, internalSubnet, "subnet", "router:external"))
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/conf/policies/network.py#L361-L372
// https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/converters.py#L29-L42
func TestNetworkExternalRefusalsWire(t *testing.T) {
	instance := startServer(t, "")
	owner := authenticate(t, instance)
	admin := issueAdminToken(t, instance, "").ID

	memberFalseStatus, memberFalse := networkPolicySend(t, instance, http.MethodPost, networksPath,
		`{"network":{"router:external":false}}`, owner.Token())
	memberTrueStatus, memberTrue := networkPolicySend(t, instance, http.MethodPost, networksPath,
		`{"network":{"router:external":true}}`, owner.Token())
	memberUpdateStatus, memberUpdate := networkPolicySend(t, instance, http.MethodPut,
		networksPath+"/"+fixtureNetworkID, `{"network":{"router:external":false}}`, owner.Token())
	invalidStatus, invalid := networkPolicySend(t, instance, http.MethodPost, networksPath,
		`{"network":{"router:external":"maybe"}}`, admin)

	assert.Equal(t, http.StatusCreated, memberFalseStatus, "%s", memberFalse)
	assert.Equal(t, false, networkField(t, memberFalse, "network", "router:external"))
	assert.Equal(t, http.StatusForbidden, memberTrueStatus)
	assert.JSONEq(t, neutronPolicyRefusal("(rule:create_network and rule:create_network:router:external)"),
		string(memberTrue))
	assert.Equal(t, http.StatusForbidden, memberUpdateStatus)
	assert.JSONEq(t, neutronPolicyRefusal("(rule:update_network and rule:update_network:router:external)"),
		string(memberUpdate))
	assert.Equal(t, http.StatusBadRequest, invalidStatus)
	assert.JSONEq(t, neutronErrorBody("InvalidInput",
		"Invalid input for operation: 'maybe' cannot be converted to boolean."), string(invalid))
}

// https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/networking/v2/extensions/external/requests.go
func TestGophercloudCreatesExternalNetwork(t *testing.T) {
	instance := startServer(t, "")
	owner := authenticate(t, instance)
	member, err := openstack.NewNetworkV2(owner, gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	admin := adminNetworkClient(t, instance.URL, issueAdminToken(t, instance, "").ID)
	ctx := t.Context()
	isExternal := true
	type externalNetwork struct {
		networks.Network
		external.NetworkExternalExt
	}

	var created, read externalNetwork
	require.NoError(t, networks.Create(ctx, admin, external.CreateOptsExt{
		CreateOptsBuilder: networks.CreateOpts{Name: "outside"}, External: &isExternal,
	}).ExtractInto(&created))
	require.NoError(t, networks.Get(ctx, member, created.ID).ExtractInto(&read))

	assert.True(t, created.External)
	assert.True(t, read.External)
}
