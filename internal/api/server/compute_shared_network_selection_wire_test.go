package server_test

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/network/neutron.py#L417-L454
func TestServerWithoutNetworksSelectsASharedNetworkWire(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	owner := authenticate(t, instance)
	other := authenticateSecond(t, instance)
	network := createPolicyNetworkResource(t, instance, networksPath, `{"network":{}}`, owner.Token())
	createPolicyNetworkResource(t, instance, networkPolicySubnetsPath, fmt.Sprintf(
		`{"subnet":{"network_id":%q,"cidr":"10.1.0.0/24","ip_version":4}}`, network), owner.Token())
	createPolicyNetworkResource(t, instance, networkPath+"/v2.0/rbac-policies", fmt.Sprintf(
		`{"rbac_policy":{"object_type":"network","object_id":%q,"action":"access_as_shared","target_tenant":%q}}`,
		network, tokenProjectID(t, other)), owner.Token())

	image := uploadPropertyImage(t, instance, other.Token(),
		`{"name":"boot","disk_format":"raw","container_format":"bare"}`)

	status, _, body := computeCall(t, instance, other.Token(), http.MethodPost, "/servers",
		fmt.Sprintf(`{"server":{"name":"web","imageRef":%q,"flavorRef":"1"}}`, image))

	require.Equal(t, http.StatusAccepted, status, "%s", body)
	_, ports := networkPolicySend(t, instance, http.MethodGet, portsPath+"?network_id="+network, "", owner.Token())
	assert.Len(t, listedIDs(t, ports, "ports"), 1)
}
