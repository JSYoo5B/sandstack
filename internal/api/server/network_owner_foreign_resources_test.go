package server_test

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/attributestags"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/subnets"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/db/model_query.py#L134-L173
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/services/tag/tag_plugin.py#L55-L63
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/conf/policies/subnet.py
func TestNetworkOwnerDoesNotSeeAnotherProjectSubnet(t *testing.T) {
	instance := startServer(t, "")
	owner := authenticate(t, instance)
	network := createPolicyNetworkResource(t, instance, networksPath, `{"network":{}}`, owner.Token())
	subnet := createPolicyNetworkResource(t, instance, networkPolicySubnetsPath, fmt.Sprintf(
		`{"subnet":{"network_id":%q,"cidr":"10.2.0.0/24","ip_version":4}}`, network),
		issueAdminToken(t, instance, "").ID)
	client, err := openstack.NewNetworkV2(owner, gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	missing := neutronErrorBody("SubnetNotFound", "Subnet "+subnet+" could not be found.")
	untagged := neutronErrorBody("TagResourceNotFound", "Resource subnets "+subnet+" could not be found.")
	url := networkPolicySubnetsPath + "/" + subnet

	for _, test := range []struct{ method, path, body, expected string }{
		{http.MethodGet, url, "", missing},
		{http.MethodDelete, url, "", missing},
		{http.MethodGet, url + "/tags", "", untagged},
		{http.MethodPut, url + "/tags/blue", "", untagged},
		{http.MethodDelete, url + "/tags", "", untagged},
	} {
		status, body := networkPolicySend(t, instance, test.method, test.path, test.body, owner.Token())

		assert.Equal(t, http.StatusNotFound, status, "%s %s", test.method, test.path)
		assert.JSONEq(t, test.expected, string(body), "%s %s", test.method, test.path)
	}
	_, err = subnets.Get(t.Context(), client, subnet).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/conf/policies/port.py
func TestGophercloudNetworkOwnerReadsAndDeletesAnotherProjectPortTags(t *testing.T) {
	instance := startServer(t, "")
	owner := authenticate(t, instance)
	network := createPolicyNetworkResource(t, instance, networksPath, `{"network":{}}`, owner.Token())
	admin := issueAdminToken(t, instance, "")
	port := createPolicyNetworkResource(t, instance, portsPath,
		fmt.Sprintf(`{"port":{"network_id":%q}}`, network), admin.ID)
	ctx := t.Context()
	adminClient := adminNetworkClient(t, instance.URL, admin.ID)
	require.NoError(t, attributestags.Add(ctx, adminClient, "ports", port, "blue").ExtractErr())
	require.NoError(t, attributestags.Add(ctx, adminClient, "ports", port, "red").ExtractErr())
	client, err := openstack.NewNetworkV2(owner, gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)

	listed, listErr := attributestags.List(ctx, client, "ports", port).Extract()
	addErr := attributestags.Add(ctx, client, "ports", port, "green").ExtractErr()
	_, replaceErr := attributestags.ReplaceAll(ctx, client, "ports", port,
		attributestags.ReplaceAllOpts{Tags: []string{"green"}}).Extract()
	removeErr := attributestags.Delete(ctx, client, "ports", port, "blue").ExtractErr()
	remaining, remainingErr := attributestags.List(ctx, client, "ports", port).Extract()
	clearErr := attributestags.DeleteAll(ctx, client, "ports", port).ExtractErr()

	require.NoError(t, listErr)
	assert.Equal(t, []string{"blue", "red"}, listed)
	assert.True(t, gophercloud.ResponseCodeIs(addErr, http.StatusForbidden), "%v", addErr)
	assert.True(t, gophercloud.ResponseCodeIs(replaceErr, http.StatusForbidden), "%v", replaceErr)
	assert.NoError(t, removeErr)
	require.NoError(t, remainingErr)
	assert.Equal(t, []string{"red"}, remaining)
	assert.NoError(t, clearErr)
}
