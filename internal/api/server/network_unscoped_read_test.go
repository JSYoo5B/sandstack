package server_test

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/attributestags"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/networks"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/subnets"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func unscopedNetworkClient(t *testing.T, instanceURL string) *gophercloud.ServiceClient {
	t.Helper()
	provider, _ := newUnscopedIdentityClient(t, instanceURL+identityPath)
	return &gophercloud.ServiceClient{
		ProviderClient: provider,
		Endpoint:       instanceURL + networkPath + "/",
		ResourceBase:   instanceURL + networkPath + "/v2.0/",
		Type:           "network",
	}
}

// https://github.com/openstack/neutron/blob/ba6e6096ce38b124d8afbfb347dd35e4e31ffd3f/neutron/conf/policies/network.py#L196-L204
// https://github.com/openstack/neutron/blob/ba6e6096ce38b124d8afbfb347dd35e4e31ffd3f/neutron/conf/policies/subnet.py#L124-L144
// https://github.com/openstack/neutron/blob/ba6e6096ce38b124d8afbfb347dd35e4e31ffd3f/neutron/db/external_net_db.py#L68-L82
func TestGophercloudReadsExternalNeutronResourcesWithUnscopedToken(t *testing.T) {
	instance := startServer(t, "")
	resources := createFloatingIPResources(t, authenticate(t, instance))
	client := unscopedNetworkClient(t, instance.URL)
	ctx := t.Context()
	pages, err := networks.List(client, networks.ListOpts{}).AllPages(ctx)
	require.NoError(t, err)
	listedNetworks, err := networks.ExtractNetworks(pages)
	require.NoError(t, err)
	require.Len(t, listedNetworks, 1)
	assert.Equal(t, externalNetworkID, listedNetworks[0].ID)
	assert.Equal(t, externalProjectID, listedNetworks[0].ProjectID)
	shownNetwork, err := networks.Get(ctx, client, externalNetworkID).Extract()
	require.NoError(t, err)
	assert.Equal(t, listedNetworks[0], *shownNetwork)
	pages, err = subnets.List(client, subnets.ListOpts{}).AllPages(ctx)
	require.NoError(t, err)
	listedSubnets, err := subnets.ExtractSubnets(pages)
	require.NoError(t, err)
	require.Len(t, listedSubnets, 1)
	assert.Equal(t, externalSubnetID, listedSubnets[0].ID)
	assert.Equal(t, externalNetworkID, listedSubnets[0].NetworkID)
	shownSubnet, err := subnets.Get(ctx, client, externalSubnetID).Extract()
	require.NoError(t, err)
	assert.Equal(t, listedSubnets[0], *shownSubnet)
	for _, id := range []string{resources.networkID, missingNetworkMarker} {
		_, err := networks.Get(ctx, client, id).Extract()
		assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
	}
	for _, id := range []string{resources.subnetID, missingNetworkMarker} {
		_, err := subnets.Get(ctx, client, id).Extract()
		assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
	}
	for kind, id := range map[string]string{"networks": externalNetworkID, "subnets": externalSubnetID} {
		_, listErr := attributestags.List(ctx, client, kind, id).Extract()
		_, confirmErr := attributestags.Confirm(ctx, client, kind, id, "absent").Extract()

		assert.True(t, gophercloud.ResponseCodeIs(listErr, http.StatusForbidden), "%v", listErr)
		assert.True(t, gophercloud.ResponseCodeIs(confirmErr, http.StatusForbidden), "%v", confirmErr)
	}
	pages, err = extensions.List(client).AllPages(ctx)
	require.NoError(t, err)
	listedExtensions, err := extensions.ExtractExtensions(pages)
	require.NoError(t, err)
	assert.NotEmpty(t, listedExtensions)
	shownExtension, err := extensions.Get(ctx, client, "security-group").Extract()
	require.NoError(t, err)
	assert.Contains(t, listedExtensions, extensions.Extension{Extension: *shownExtension})
	_, err = extensions.Get(ctx, client, "unknown-extension").Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
}

// https://github.com/openstack/neutron/blob/ba6e6096ce38b124d8afbfb347dd35e4e31ffd3f/neutron/conf/policies/network.py#L266-L275
// https://github.com/openstack/neutron/blob/ba6e6096ce38b124d8afbfb347dd35e4e31ffd3f/neutron/conf/policies/subnet.py#L165-L184
func TestNeutronUnscopedReadVisibilityAndWriteBoundary(t *testing.T) {
	instance := startServer(t, "")
	resources := createFloatingIPResources(t, authenticate(t, instance))
	client := unscopedNetworkClient(t, instance.URL)
	auth := map[string]string{"X-Auth-Token": client.Token()}
	for _, resource := range []struct{ collection, privateID, externalID, kind string }{
		{networksPath, resources.networkID, externalNetworkID, "network"},
		{subnetsPath, resources.subnetID, externalSubnetID, "subnet"},
	} {
		for _, id := range []string{resource.privateID, missingNetworkMarker} {
			status, headers, body := request(t, instance, http.MethodGet, resource.collection+"/"+id, "", auth)

			requireJSON(t, headers)
			assert.Equal(t, http.StatusNotFound, status, "%s", body)
			kind := "NetworkNotFound"
			if resource.kind == "subnet" {
				kind = "SubnetNotFound"
			}
			assertPortNeutronError(t, body, kind)
		}
		status, _, body := request(t, instance, http.MethodGet,
			resource.collection+"/"+resource.privateID+"/tags", "", auth)
		assert.Equal(t, http.StatusForbidden, status, "%s", body)
		assert.JSONEq(t, fmt.Sprintf(`{"NeutronError":{"type":"PolicyNotAuthorized","message":%q,"detail":""}}`,
			"rule:get_"+resource.kind+":tags is disallowed by policy"), string(body))
		status, _, body = request(t, instance, http.MethodGet,
			resource.collection+"/"+missingNetworkMarker+"/tags", "", auth)
		assert.Equal(t, http.StatusInternalServerError, status, "%s", body)
		assert.JSONEq(t, `{"NeutronError":{"type":"HTTPInternalServerError",`+
			`"message":"Request Failed: internal server error while processing your request.","detail":""}}`, string(body))
	}
	for _, create := range []struct{ name, path, body string }{
		{"network", networksPath, `{"network":{"name":"denied"}}`},
		{"subnet", subnetsPath, fmt.Sprintf(`{"subnet":{"network_id":%q,"ip_version":4,"cidr":"198.51.100.0/24"}}`, externalNetworkID)},
		{"port", portsPath, fmt.Sprintf(`{"port":{"network_id":%q}}`, resources.networkID)},
		{"router", routersPath, `{"router":{"name":"denied"}}`},
		{"security group", securityGroupsPath, `{"security_group":{"name":"denied"}}`},
		{"floating IP", floatingIPsPath, fmt.Sprintf(`{"floatingip":{"floating_network_id":%q}}`, externalNetworkID)},
	} {
		t.Run("create "+create.name+" without a project", func(t *testing.T) {
			status, _, body := request(t, instance, http.MethodPost, create.path, create.body, auth)

			assert.Equal(t, http.StatusBadRequest, status, "%s", body)
			assert.JSONEq(t, `{"NeutronError":{"type":"HTTPBadRequest",`+
				`"message":"Running without keystone AuthN requires that project_id is specified","detail":""}}`, string(body))
		})
	}
	status, _, ports := request(t, instance, http.MethodGet, portsPath+"?network_id="+externalNetworkID, "", auth)
	assert.Equal(t, http.StatusOK, status, "%s", ports)
	assert.JSONEq(t, `{"ports":[]}`, string(ports))
	status, _, port := request(t, instance, http.MethodGet, portsPath+"/"+resources.portID, "", auth)
	assert.Equal(t, http.StatusNotFound, status, "%s", port)
	assertPortNeutronError(t, port, "PortNotFound")
	for _, operation := range []struct{ name, method, path, body string }{
		{"update network", http.MethodPut, networksPath + "/" + externalNetworkID, `{"network":{"name":"denied"}}`},
		{"delete network", http.MethodDelete, networksPath + "/" + externalNetworkID, ""},
		{"update subnet", http.MethodPut, subnetsPath + "/" + externalSubnetID, `{"subnet":{"name":"denied"}}`},
		{"delete subnet", http.MethodDelete, subnetsPath + "/" + externalSubnetID, ""},
		{"create tags", http.MethodPost, networksPath + "/" + externalNetworkID + "/tags", `{"tags":["denied"]}`},
		{"replace tags", http.MethodPut, networksPath + "/" + externalNetworkID + "/tags", `{"tags":["denied"]}`},
		{"delete tags", http.MethodDelete, networksPath + "/" + externalNetworkID + "/tags", ""},
		{"add tag", http.MethodPut, networksPath + "/" + externalNetworkID + "/tags/denied", ""},
		{"delete tag", http.MethodDelete, networksPath + "/" + externalNetworkID + "/tags/denied", ""},
	} {
		t.Run(operation.name, func(t *testing.T) {
			status, headers, body := request(t, instance, operation.method, operation.path, operation.body, auth)

			requireJSON(t, headers)
			assert.Equal(t, http.StatusForbidden, status, "%s", body)
			assertPortNeutronError(t, body, "PolicyNotAuthorized")
			assert.Empty(t, headers.Get("WWW-Authenticate"))
		})
	}
	for _, headers := range []map[string]string{nil, {"X-Auth-Token": "invalid-token"}} {
		for _, path := range []string{networksPath, subnetsPath, networksPath + "/" + externalNetworkID,
			subnetsPath + "/" + externalSubnetID, networksPath + "/" + externalNetworkID + "/tags", networkExtensionsPath} {
			status, responseHeaders, body := request(t, instance, http.MethodGet, path, "", headers)

			requireJSON(t, responseHeaders)
			assert.Equal(t, http.StatusUnauthorized, status, "%s", body)
			assertWireError(t, body, http.StatusUnauthorized)
			assert.Equal(t, `Keystone uri="`+instance.URL+`/identity"`, responseHeaders.Get("WWW-Authenticate"))
		}
	}
}

func TestUnscopedExternalNeutronReadsObserveDetailFaults(t *testing.T) {
	instance := startServer(t, "")
	resources := createFloatingIPResources(t, authenticate(t, instance))
	client := unscopedNetworkClient(t, instance.URL)
	ctx := t.Context()
	baseline, err := networks.Get(ctx, client, externalNetworkID).Extract()
	require.NoError(t, err)
	admin := map[string]string{"X-SandStack-Admin-Token": adminToken}
	control := "/_sandstack/network/networks/" + externalNetworkID
	for _, suffix := range []string{"/stale-detail", "/fault", "/unavailable-detail"} {
		status, _, body := request(t, instance, http.MethodPut, control+suffix, "", admin)
		require.Equal(t, http.StatusNoContent, status, "%s", body)
	}

	_, err = networks.Get(ctx, client, externalNetworkID).Extract()

	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusServiceUnavailable), "%v", err)
	stale, err := networks.Get(ctx, client, externalNetworkID).Extract()
	require.NoError(t, err)
	assert.Equal(t, baseline, stale)
	pages, err := networks.List(client, networks.ListOpts{}).AllPages(ctx)
	require.NoError(t, err)
	current, err := networks.ExtractNetworks(pages)
	require.NoError(t, err)
	require.Len(t, current, 1)
	assert.Equal(t, "DOWN", current[0].Status)
	status, _, body := request(t, instance, http.MethodDelete, control+"/stale-detail", "", admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	shown, err := networks.Get(ctx, client, externalNetworkID).Extract()
	require.NoError(t, err)
	assert.Equal(t, current[0], *shown)
	privateBaseline, err := networks.Get(ctx, resources.service, resources.networkID).Extract()
	require.NoError(t, err)
	status, _, body = request(t, instance, http.MethodPut,
		"/_sandstack/network/networks/"+resources.networkID+"/unavailable-detail", "", admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)

	_, err = networks.Get(ctx, client, resources.networkID).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
	_, err = networks.List(client, networks.ListOpts{Limit: 1, Marker: resources.networkID}).AllPages(ctx)
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
	_, err = networks.Get(ctx, resources.service, resources.networkID).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusServiceUnavailable), "%v", err)
	recovered, err := networks.Get(ctx, resources.service, resources.networkID).Extract()
	require.NoError(t, err)
	assert.Equal(t, privateBaseline, recovered)
}
