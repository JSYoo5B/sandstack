package network

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/api/extensions.py#L455-L482
// https://github.com/openstack/neutron/blob/e11d7c9e3d72d53f8eb92b2a9d4c96f1e6e965c5/neutron/api/extensions.py#L126-L130
func TestListExtensionsKeepsNeutronLoadOrder(t *testing.T) {
	recorder := httptest.NewRecorder()

	listExtensions(recorder, httptest.NewRequest(http.MethodGet, Path+"/extensions", nil), "project")

	require.Equal(t, http.StatusOK, recorder.Code)
	var listed struct {
		Extensions []extensionBody `json:"extensions"`
	}
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &listed))
	aliases := make([]string, len(listed.Extensions))
	for i, item := range listed.Extensions {
		aliases[i] = item.Alias
		assert.NotNil(t, item.Links, item.Alias)
	}
	assert.Equal(t, []string{
		"address-group",
		"address-scope",
		"agent",
		"agent_sort_key",
		"allowed-address-pairs",
		"auto-allocated-topology",
		"availability_zone",
		"availability_zone_filter",
		"default-subnetpools",
		"dhcp_agent_scheduler",
		"dns-integration",
		"dns-domain-ports",
		"dns-integration-domain-keywords",
		"empty-string-filtering",
		"expose-port-forwarding-in-fip",
		"external-net",
		"extra_dhcp_opt",
		"extraroute",
		"extraroute-atomic",
		"filter-validation",
		"floating-ip-port-forwarding-description",
		"floating-ip-port-forwarding-detail",
		"floating-ip-port-forwarding-port-ranges",
		"fip-port-details",
		"flavors",
		"floating-ip-port-forwarding",
		"floatingip-pools",
		"floating-ip-router-writable",
		"ip_allocation",
		"ip-substring-filtering",
		"l2_adjacency",
		"router",
		"l3-agent-scheduler-ha-chassis-priority",
		"enable-default-route-bfd",
		"enable-default-route-ecmp",
		"ext-gw-mode",
		"l3-ha",
		"external-gateway-multihoming",
		"l3-flavors",
		"l3_agent_scheduler",
		"multi-provider",
		"net-mtu",
		"net-mtu-writable",
		"network_availability_zone",
		"network-ip-availability",
		"network-ip-availability-details",
		"pagination",
		"port-device-profile",
		"port-mac-address-regenerate",
		"port-numa-affinity-policy",
		"port-numa-affinity-policy-socket",
		"port-resource-request",
		"port-resource-request-groups",
		"binding",
		"binding-extended",
		"port-security",
		"project-id",
		"provider",
		"qinq",
		"qos",
		"qos-bw-limit-direction",
		"qos-bw-minimum-ingress",
		"qos-default",
		"qos-fip",
		"qos-fip-network-policy",
		"qos-gateway-ip",
		"qos-port-network-policy",
		"qos-pps-minimum",
		"qos-pps-minimum-rule-alias",
		"qos-pps",
		"qos-rule-type-details",
		"qos-rule-type-filter",
		"qos-rules-alias",
		"quota-check-limit",
		"quota-check-limit-default",
		"quotas",
		"quota_details",
		"rbac-policies",
		"rbac-address-group",
		"rbac-address-scope",
		"rbac-security-groups",
		"rbac-subnetpool",
		"revision-if-match",
		"standard-attr-revisions",
		"router_availability_zone",
		"router-availability-zone-hints-writable",
		"router-enable-snat",
		"security-groups-default-rules",
		"security-groups-default-statefulness",
		"security-groups-normalized-cidr",
		"port-security-groups-filtering",
		"security-groups-remote-address-group",
		"security-groups-rules-belongs-to-default-sg",
		"security-groups-shared-filtering",
		"security-group",
		"segment",
		"segments-peer-subnet-host-routes",
		"service-type",
		"sorting",
		"standard-attr-segment",
		"standard-attr-description",
		"stateful-security-group",
		"subnet-dns-publish-fixed-ip",
		"subnet-external-network",
		"subnet_onboard",
		"subnet-segmentid-writable",
		"subnet-service-types",
		"subnet_allocation",
		"subnetpool-prefix-ops",
		"tag-creation",
		"tag-ports-during-bulk-creation",
		"standard-attr-tag",
		"standard-attr-timestamp",
		"trunk",
		"trunk-details",
		"vlan-transparent",
	}, aliases)
}

func TestShowExtensionByAlias(t *testing.T) {
	show := func(alias string) *httptest.ResponseRecorder {
		routeContext := chi.NewRouteContext()
		routeContext.URLParams.Add("alias", alias)
		request := httptest.NewRequest(http.MethodGet, Path+"/extensions/"+alias, nil)
		request = request.WithContext(context.WithValue(request.Context(), chi.RouteCtxKey, routeContext))
		request.Header.Set("Accept", "application/json")
		recorder := httptest.NewRecorder()
		showExtension(recorder, request, "project")
		return recorder
	}

	known := show("port-security")
	dhcp := show("extra_dhcp_opt")
	tagCreation := show("tag-creation")
	omitted := show("uplink-status-propagation")

	assert.Equal(t, http.StatusOK, known.Code)
	assert.JSONEq(t, `{"extension":{"name":"Port Security","alias":"port-security",`+
		`"description":"Provides port security","updated":"2012-07-23T10:00:00-00:00","links":[]}}`,
		known.Body.String())

	// https://github.com/openstack/neutron-lib/blob/5da6489a724035ee44107a2ef114e157c08bff62/neutron_lib/api/definitions/extra_dhcp_opt.py#L58-L86
	require.Equal(t, http.StatusOK, dhcp.Code)
	assert.JSONEq(t, `{"extension":{"name":"Neutron Extra DHCP options","alias":"extra_dhcp_opt",`+
		`"description":"Extra options configuration for DHCP. `+
		`For example PXE boot options to DHCP clients can `+
		`be specified (e.g. tftp-server, server-ip-address, bootfile-name)",`+
		`"updated":"2013-03-17T12:00:00-00:00","links":[]}}`, dhcp.Body.String())

	// Preserve the upstream timestamp literally, including its unusual month.
	// https://github.com/openstack/neutron-lib/blob/cca43bd8ff1609f6310487d1f8f9c9bc4640fa6e/neutron_lib/api/definitions/tag_creation.py#L23-L34
	// https://github.com/openstack/neutron/blob/be6fd1aa6e4e1761a2f7d001ee54b2c904e3343c/neutron/extensions/tag_creation.py#L15-L20
	require.Equal(t, http.StatusOK, tagCreation.Code)
	assert.JSONEq(t, `{"extension":{"name":"Tag creation extension","alias":"tag-creation",`+
		`"description":"Allow to create multiple tags for a resource",`+
		`"updated":"2024-23-07T10:00:00-00:00","links":[]}}`, tagCreation.Body.String())

	assert.Equal(t, http.StatusNotFound, omitted.Code)
	assert.JSONEq(t, `{"message":"The resource could not be found.<br /><br />\nExtension with alias `+
		`uplink-status-propagation does not exist\n\n","code":"404 Not Found","title":"Not Found"}`, omitted.Body.String())
}
