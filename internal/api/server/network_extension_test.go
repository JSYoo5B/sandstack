package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const networkExtensionsPath = networkPath + "/v2.0/extensions"

// https://github.com/openstack/neutron/blob/b30db8579b9d89d961c5c76e61026dea7a60c576/neutron/pecan_wsgi/controllers/extensions.py#L22-L59
// https://github.com/openstack/neutron/blob/b30db8579b9d89d961c5c76e61026dea7a60c576/neutron/api/extensions.py#L116-L124
func TestGophercloudDiscoversNeutronExtensions(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	client, err := openstack.NewNetworkV2(provider, gophercloud.EndpointOpts{
		Region: "RegionOne", Availability: gophercloud.AvailabilityPublic,
	})
	require.NoError(t, err)
	ctx := t.Context()

	pages, listErr := extensions.List(client).AllPages(ctx)
	shown, showErr := extensions.Get(ctx, client, "extraroute-atomic").Extract()
	dhcp, dhcpErr := extensions.Get(ctx, client, "extra_dhcp_opt").Extract()
	tagCreation, tagCreationErr := extensions.Get(ctx, client, "tag-creation").Extract()
	_, missingErr := extensions.Get(ctx, client, "uplink-status-propagation").Extract()

	// https://github.com/openstack/neutron-lib/blob/cca43bd8ff1609f6310487d1f8f9c9bc4640fa6e/neutron_lib/api/definitions/tag_creation.py#L23-L34
	require.NoError(t, tagCreationErr)
	assert.Equal(t, "Tag creation extension", tagCreation.Name)
	assert.Equal(t, "tag-creation", tagCreation.Alias)
	assert.Equal(t, "Allow to create multiple tags for a resource", tagCreation.Description)
	assert.Equal(t, "2024-23-07T10:00:00-00:00", tagCreation.Updated)
	assert.Empty(t, tagCreation.Links)

	require.NoError(t, listErr)
	listed, err := extensions.ExtractExtensions(pages)
	require.NoError(t, err)
	byAlias := make(map[string]extensions.Extension, len(listed))
	for _, item := range listed {
		assert.NotContains(t, byAlias, item.Alias)
		byAlias[item.Alias] = item
	}
	// https://github.com/openstack/neutron/blob/be6fd1aa6e4e1761a2f7d001ee54b2c904e3343c/neutron/api/extensions.py#L454-L480
	assert.Equal(t, *tagCreation, byAlias["tag-creation"].Extension)

	// https://github.com/openstack/neutron-lib/blob/5da6489a724035ee44107a2ef114e157c08bff62/neutron_lib/api/definitions/extra_dhcp_opt.py#L58-L86
	// https://github.com/openstack/neutron/blob/e11d7c9e3d72d53f8eb92b2a9d4c96f1e6e965c5/neutron/api/extensions.py#L454-L492
	require.NoError(t, dhcpErr)
	assert.Equal(t, "Neutron Extra DHCP options", dhcp.Name)
	assert.Equal(t, "extra_dhcp_opt", dhcp.Alias)
	assert.Equal(t, "Extra options configuration for DHCP. "+
		"For example PXE boot options to DHCP clients can "+
		"be specified (e.g. tftp-server, server-ip-address, bootfile-name)", dhcp.Description)
	assert.Equal(t, "2013-03-17T12:00:00-00:00", dhcp.Updated)
	assert.Empty(t, dhcp.Links)
	assert.Equal(t, *dhcp, byAlias["extra_dhcp_opt"].Extension)
	require.NoError(t, showErr)
	assert.Equal(t, "Atomically add/remove extra routes", shown.Name)
	assert.Equal(t, "2019-07-10T00:00:00+00:00", shown.Updated)
	assert.Empty(t, shown.Links)
	assert.True(t, gophercloud.ResponseCodeIs(missingErr, http.StatusNotFound), "%v", missingErr)
}

// https://github.com/openstack/neutron/blob/b30db8579b9d89d961c5c76e61026dea7a60c576/neutron/pecan_wsgi/controllers/extensions.py#L46-L59
// https://github.com/openstack/neutron/blob/b30db8579b9d89d961c5c76e61026dea7a60c576/neutron/api/api_common.py#L486-L494
// https://github.com/openstack/neutron/blob/b30db8579b9d89d961c5c76e61026dea7a60c576/neutron/extensions/securitygroup.py#L304-L318
// https://github.com/openstack/neutron-lib/blob/e80ebb3510605e7f703abffad23f2b7a8d0a9c1b/neutron_lib/api/definitions/l3_ext_gw_mode.py#L28-L35
// https://github.com/openstack/neutron-lib/blob/e80ebb3510605e7f703abffad23f2b7a8d0a9c1b/neutron_lib/api/definitions/l3.py#L20-L47
func TestNeutronExtensionWire(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	auth := map[string]string{"X-Auth-Token": provider.Token()}

	listStatus, listHeaders, listBody := request(t, instance, http.MethodGet, networkExtensionsPath, "", auth)
	groupStatus, _, groupBody := request(t, instance, http.MethodGet,
		networkExtensionsPath+"/security-group", "", auth)
	gatewayStatus, _, gatewayBody := request(t, instance, http.MethodGet,
		networkExtensionsPath+"/ext-gw-mode", "", auth)
	missingStatus, _, missingBody := request(t, instance, http.MethodGet,
		networkExtensionsPath+"/uplink-status-propagation", "", auth)
	tagCreationStatus, tagCreationHeaders, tagCreationBody := request(t, instance, http.MethodGet,
		networkExtensionsPath+"/tag-creation", "", auth)
	tagStatus, _, tagBody := request(t, instance, http.MethodGet,
		networkExtensionsPath+"/standard-attr-tag", "", auth)
	unauthorized, _, _ := request(t, instance, http.MethodGet, networkExtensionsPath, "", nil)

	require.Equal(t, http.StatusOK, listStatus, "%s", listBody)
	requireJSON(t, listHeaders)
	var listed struct {
		Extensions []json.RawMessage `json:"extensions"`
	}
	require.NoError(t, json.Unmarshal(listBody, &listed))
	byAlias := make(map[string]string, len(listed.Extensions))
	for _, item := range listed.Extensions {
		var identified struct {
			Alias string `json:"alias"`
		}
		require.NoError(t, json.Unmarshal(item, &identified))
		assert.NotContains(t, byAlias, identified.Alias)
		byAlias[identified.Alias] = string(item)
	}
	assert.JSONEq(t, `{"name":"Allowed Address Pairs","alias":"allowed-address-pairs",`+
		`"description":"Provides allowed address pairs","updated":"2013-07-23T10:00:00-00:00","links":[]}`,
		byAlias["allowed-address-pairs"])
	// https://github.com/openstack/neutron-lib/blob/5da6489a724035ee44107a2ef114e157c08bff62/neutron_lib/api/definitions/extra_dhcp_opt.py#L58-L86
	assert.JSONEq(t, `{"name":"Neutron Extra DHCP options","alias":"extra_dhcp_opt",`+
		`"description":"Extra options configuration for DHCP. `+
		`For example PXE boot options to DHCP clients can `+
		`be specified (e.g. tftp-server, server-ip-address, bootfile-name)",`+
		`"updated":"2013-03-17T12:00:00-00:00","links":[]}`,
		byAlias["extra_dhcp_opt"])
	assert.JSONEq(t, `{"name":"Neutron L3 Router","alias":"router",`+
		`"description":"Router abstraction for basic L3 forwarding between L2 Neutron networks and `+
		`access to external networks via a NAT gateway.","updated":"2012-07-20T10:00:00-00:00","links":[]}`,
		byAlias["router"])
	// https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/api/definitions/ip_substring_port_filtering.py#L20-L41
	assert.JSONEq(t, `{"name":"IP address substring filtering","alias":"ip-substring-filtering",`+
		`"description":"Provides IP address substring filtering when listing ports",`+
		`"updated":"2017-11-28T09:00:00-00:00","links":[]}`, byAlias["ip-substring-filtering"])
	// https://github.com/openstack/neutron-lib/blob/e80ebb3510605e7f703abffad23f2b7a8d0a9c1b/neutron_lib/api/definitions/floatingip_router_writable.py#L21-L48
	assert.JSONEq(t, `{"name":"Floating IP Router (writable)","alias":"floating-ip-router-writable",`+
		`"description":"Provides a writable router_id attribute for a floating IP resource.",`+
		`"updated":"2026-08-05T00:00:00-00:00","links":[]}`,
		byAlias["floating-ip-router-writable"])
	assert.Equal(t, http.StatusOK, groupStatus)
	assert.JSONEq(t, `{"extension":{"name":"security-group","alias":"security-group",`+
		`"description":"The security groups extension.","updated":"2012-10-05T10:00:00-00:00","links":[]}}`,
		string(groupBody))
	assert.Equal(t, http.StatusOK, gatewayStatus)
	assert.JSONEq(t, `{"extension":{"name":"Neutron L3 Configurable external gateway mode",`+
		`"alias":"ext-gw-mode","description":"Extension of the router abstraction for specifying `+
		`whether SNAT should occur on the external gateway","updated":"2013-03-28T10:00:00-00:00","links":[]}}`,
		string(gatewayBody))
	assert.Equal(t, http.StatusNotFound, missingStatus)
	assert.JSONEq(t, `{"NeutronError":{"type":"HTTPNotFound",`+
		`"message":"Extension with alias uplink-status-propagation does not exist","detail":""}}`,
		string(missingBody))
	// https://github.com/openstack/neutron-lib/blob/cca43bd8ff1609f6310487d1f8f9c9bc4640fa6e/neutron_lib/api/definitions/tag_creation.py#L23-L34
	const tagCreation = `{"name":"Tag creation extension","alias":"tag-creation",` +
		`"description":"Allow to create multiple tags for a resource","updated":"2024-23-07T10:00:00-00:00","links":[]}`
	assert.JSONEq(t, tagCreation, byAlias["tag-creation"])
	assert.Equal(t, http.StatusOK, tagCreationStatus)
	requireJSON(t, tagCreationHeaders)
	assert.JSONEq(t, `{"extension":`+tagCreation+`}`, string(tagCreationBody))
	// https://github.com/openstack/neutron/blob/ba6e6096ce38b124d8afbfb347dd35e4e31ffd3f/neutron/extensions/tagging.py#L323-L341
	assert.Equal(t, http.StatusOK, tagStatus)
	const standardTag = `{"name":"Tag support for resources with standard attribute: ` +
		`network, subnet, subnetpool, port, router, security_group, floatingip, trunk, policy","alias":"standard-attr-tag",` +
		`"description":"Enables to set tag on resources with standard attribute.",` +
		`"updated":"2017-01-01T00:00:00-00:00","links":[]}`
	assert.JSONEq(t, standardTag, byAlias["standard-attr-tag"])
	assert.JSONEq(t, `{"extension":`+standardTag+`}`, string(tagBody))
	assert.Equal(t, http.StatusUnauthorized, unauthorized)
}
