package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/provider"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/networks"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func networkSegments(t *testing.T, body []byte) (json.RawMessage, bool) {
	t.Helper()
	var envelope map[string]map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(body, &envelope), "%s", body)
	segments, found := envelope["network"]["segments"]
	return segments, found
}

// https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/definitions/multiprovidernet.py#L68-L79
// https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/validators/multiprovidernet.py#L26-L44
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/plugins/ml2/managers.py#L121-L135
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/plugins/ml2/managers.py#L164-L181
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/plugins/ml2/plugin.py#L1178-L1227
func TestNetworkMultipleSegmentsWire(t *testing.T) {
	instance := startServer(t, "")
	owner := authenticate(t, instance)
	admin := issueAdminToken(t, instance, "").ID
	ownerProject := tokenProjectID(t, owner)
	networkID := createPolicyNetworkResource(t, instance, networksPath, `{"network":{"project_id":"`+ownerProject+
		`","segments":[{"provider:network_type":"geneve"},{"provider:network_type":"vlan",`+
		`"provider:physical_network":"public","provider:segmentation_id":"7"},`+
		`{"provider:network_type":"geneve","provider:segmentation_id":0}]}}`, admin)
	singleID := createPolicyNetworkResource(t, instance, networksPath,
		`{"network":{"segments":[{"provider:network_type":"local","provider:physical_network":null}]}}`, admin)
	path := networksPath + "/" + networkID

	_, adminShow := networkPolicySend(t, instance, http.MethodGet, path, "", admin)
	_, memberShow := networkPolicySend(t, instance, http.MethodGet, path, "", owner.Token())
	_, single := networkPolicySend(t, instance, http.MethodGet, networksPath+"/"+singleID, "", admin)
	updateStatus, updated := networkPolicySend(t, instance, http.MethodPut, path,
		`{"network":{"segments":[{"provider:network_type":"flat"}],"name":"renamed"}}`, admin)
	segmentStatus, segmentUpdate := networkPolicySend(t, instance, http.MethodPut, path,
		`{"network":{"provider:segmentation_id":8}}`, admin)
	_, byVLAN := networkPolicySend(t, instance, http.MethodGet,
		networksPath+"?provider:network_type=vlan&provider:segmentation_id=7", "", admin)
	_, mismatched := networkPolicySend(t, instance, http.MethodGet,
		networksPath+"?provider:network_type=geneve&provider:segmentation_id=7", "", admin)

	segments, found := networkSegments(t, adminShow)
	require.True(t, found, "%s", adminShow)
	assert.JSONEq(t, `[
		{"provider:network_type":"geneve","provider:physical_network":"","provider:segmentation_id":2},
		{"provider:network_type":"vlan","provider:physical_network":"public","provider:segmentation_id":7},
		{"provider:network_type":"geneve","provider:physical_network":"","provider:segmentation_id":3}
	]`, string(segments))
	assert.Empty(t, providerAttributes(t, adminShow, "network"))
	assert.Equal(t, float64(1442), providerNetworkView(t, adminShow)["mtu"])
	_, memberFound := networkSegments(t, memberShow)
	assert.False(t, memberFound)
	assert.Empty(t, providerAttributes(t, memberShow, "network"))
	_, singleFound := networkSegments(t, single)
	assert.False(t, singleFound)
	assert.Equal(t, providerView("local", nil, nil, 1500), providerNetworkView(t, single))
	require.Equal(t, http.StatusOK, updateStatus, "%s", updated)
	updatedSegments, _ := networkSegments(t, updated)
	assert.JSONEq(t, string(segments), string(updatedSegments))
	assert.Equal(t, http.StatusBadRequest, segmentStatus)
	assert.JSONEq(t, neutronErrorBody("InvalidInput", "Invalid input for operation: Provider network attributes "+
		"can be updated only in provider networks with a single segment.."), string(segmentUpdate))
	assert.Equal(t, []string{networkID}, listedIDs(t, byVLAN, "networks"))
	assert.Empty(t, listedIDs(t, mismatched, "networks"))
}

// https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/exceptions/multiprovidernet.py
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/conf/policies/network.py#L126-L137
func TestNetworkMultipleSegmentRefusalsWire(t *testing.T) {
	instance := startServer(t, "")
	owner := authenticate(t, instance)
	admin := issueAdminToken(t, instance, "").ID

	for _, test := range []struct {
		name, body, token, kind, message string
		status                           int
	}{
		{"with provider values", `{"provider:network_type":"geneve","segments":[]}`, admin,
			"SegmentsSetInConjunctionWithProviders", "Segments and provider values cannot both be set.",
			http.StatusBadRequest},
		{"duplicate", `{"segments":[{"provider:network_type":"vlan","provider:physical_network":"public",` +
			`"provider:segmentation_id":5},{"provider:network_type":"vlan","provider:physical_network":"public",` +
			`"provider:segmentation_id":5}]}`, admin,
			"SegmentsContainDuplicateEntry", "Duplicate segment entry in request.", http.StatusBadRequest},
		{"unrecognized", `{"segments":[{"provider:network_type":"geneve","mtu":1}]}`, admin,
			"HTTPBadRequest", "Unrecognized attribute(s) 'mtu'", http.StatusBadRequest},
		{"not integer", `{"segments":[{"provider:network_type":"geneve","provider:segmentation_id":"x"}]}`, admin,
			"InvalidInput", "Invalid input for operation: 'x' is not an integer.", http.StatusBadRequest},
		{"type missing", `{"segments":[{"provider:physical_network":"public"}]}`, admin,
			"InvalidInput", "Invalid input for operation: network_type required.", http.StatusBadRequest},
		{"flat in use", `{"segments":[{"provider:network_type":"geneve"},` +
			`{"provider:network_type":"flat","provider:physical_network":"public"}]}`, admin,
			"FlatNetworkInUse", "Unable to create the flat network. Physical network public is in use.",
			http.StatusConflict},
		{"member", `{"segments":[]}`, owner.Token(), "PolicyNotAuthorized",
			"(rule:create_network and rule:create_network:segments) is disallowed by policy", http.StatusForbidden},
	} {
		t.Run(test.name, func(t *testing.T) {
			status, body := networkPolicySend(t, instance, http.MethodPost, networksPath,
				`{"network":`+test.body+`}`, test.token)

			assert.Equal(t, test.status, status)
			assert.JSONEq(t, neutronErrorBody(test.kind, test.message), string(body))
		})
	}
}

// https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/networking/v2/extensions/provider/requests.go
// https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/networking/v2/extensions/provider/results.go
func TestGophercloudCreatesProviderSegments(t *testing.T) {
	instance := startServer(t, "")
	owner := authenticate(t, instance)
	member, err := openstack.NewNetworkV2(owner, gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	admin := adminNetworkClient(t, instance.URL, issueAdminToken(t, instance, "").ID)
	ctx := t.Context()
	type providerNetwork struct {
		networks.Network
		provider.NetworkProviderExt
	}

	var single, multiple providerNetwork
	require.NoError(t, networks.Create(ctx, admin, provider.CreateOptsExt{
		CreateOptsBuilder: networks.CreateOpts{Name: "vlan"},
		Segments:          []provider.Segment{{NetworkType: "vlan", PhysicalNetwork: "public", SegmentationID: 30}},
	}).ExtractInto(&single))
	require.NoError(t, networks.Create(ctx, admin, provider.CreateOptsExt{
		CreateOptsBuilder: networks.CreateOpts{Name: "multiple"},
		Segments: []provider.Segment{
			{NetworkType: "geneve", SegmentationID: 40},
			{NetworkType: "vlan", PhysicalNetwork: "public", SegmentationID: 41},
		},
	}).ExtractInto(&multiple))
	_, memberErr := networks.Create(ctx, member, provider.CreateOptsExt{
		CreateOptsBuilder: networks.CreateOpts{Name: "member"},
		Segments:          []provider.Segment{{NetworkType: "geneve"}},
	}).Extract()

	assert.Equal(t, provider.NetworkProviderExt{NetworkType: "vlan", PhysicalNetwork: "public", SegmentationID: "30"},
		single.NetworkProviderExt)
	assert.Equal(t, provider.NetworkProviderExt{Segments: []provider.Segment{
		{NetworkType: "geneve", SegmentationID: 40},
		{NetworkType: "vlan", PhysicalNetwork: "public", SegmentationID: 41},
	}}, multiple.NetworkProviderExt)
	assert.True(t, gophercloud.ResponseCodeIs(memberErr, http.StatusForbidden))
}
