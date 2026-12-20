package server_test

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func providerNetworkView(t *testing.T, body []byte) map[string]any {
	t.Helper()
	view := providerAttributes(t, body, "network")
	var envelope map[string]map[string]any
	require.NoError(t, json.Unmarshal(body, &envelope), "%s", body)
	view["mtu"] = envelope["network"]["mtu"]
	return view
}

func providerView(networkType, physicalNetwork, segmentationID any, mtu float64) map[string]any {
	return map[string]any{
		"provider:network_type": networkType, "provider:physical_network": physicalNetwork,
		"provider:segmentation_id": segmentationID, "mtu": mtu,
	}
}

// https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/definitions/provider_net.py#L63-L85
// https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/attributes.py#L208-L236
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/plugins/ml2/managers.py#L106-L135
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/plugins/ml2/drivers/type_flat.py#L78-L109
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/plugins/ml2/drivers/type_vlan.py#L212-L270
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/plugins/ml2/drivers/type_local.py#L57-L61
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/plugins/ml2/drivers/type_tunnel.py#L158-L170
// https://github.com/openstack/devstack/blob/42fbe37595cf9f2a2f8d16b4ec02cd44e54c1f61/lib/neutron_plugins/ml2#L86-L111
func TestNetworkProviderCreateRefusalsWire(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	long := strings.Repeat("n", 33)
	longPhysical := strings.Repeat("p", 65)

	for _, test := range []struct {
		name, body, kind, message string
		status                    int
	}{
		{"type not string", `{"provider:network_type":5}`, "HTTPBadRequest",
			"Invalid input for provider:network_type. Reason: '5' is not a valid string.", http.StatusBadRequest},
		{"type null", `{"provider:network_type":null}`, "HTTPBadRequest",
			"Invalid input for provider:network_type. Reason: 'None' is not a valid string.", http.StatusBadRequest},
		{"type too long", `{"provider:network_type":"` + long + `"}`, "HTTPBadRequest",
			"Invalid input for provider:network_type. Reason: '" + long + "' exceeds maximum length of 32.",
			http.StatusBadRequest},
		{"physical network too long", `{"provider:physical_network":"` + longPhysical + `"}`, "HTTPBadRequest",
			"Invalid input for provider:physical_network. Reason: '" + longPhysical +
				"' exceeds maximum length of 64.", http.StatusBadRequest},
		{"segmentation not integer", `{"provider:segmentation_id":"abc"}`, "InvalidInput",
			"Invalid input for operation: 'abc' is not an integer.", http.StatusBadRequest},
		{"segmentation null", `{"provider:segmentation_id":null}`, "InvalidInput",
			"Invalid input for operation: 'None' is not an integer.", http.StatusBadRequest},
		{"type missing", `{"provider:physical_network":"public"}`, "InvalidInput",
			"Invalid input for operation: network_type required.", http.StatusBadRequest},
		{"type unsupported", `{"provider:network_type":"vxlan"}`, "InvalidInput",
			"Invalid input for operation: network_type value 'vxlan' not supported.", http.StatusBadRequest},
		{"flat without physical network", `{"provider:network_type":"flat"}`, "InvalidInput",
			"Invalid input for operation: physical_network required for flat provider network.",
			http.StatusBadRequest},
		{"flat unknown physical network", `{"provider:network_type":"flat","provider:physical_network":"other"}`,
			"InvalidInput", "Invalid input for operation: physical_network 'other' unknown for flat provider network.",
			http.StatusBadRequest},
		{"flat segmentation", `{"provider:network_type":"flat","provider:physical_network":"public",` +
			`"provider:segmentation_id":5}`, "InvalidInput",
			"Invalid input for operation: segmentation_id prohibited for flat provider network.",
			http.StatusBadRequest},
		{"flat in use", `{"provider:network_type":"flat","provider:physical_network":"public"}`,
			"FlatNetworkInUse", "Unable to create the flat network. Physical network public is in use.",
			http.StatusConflict},
		{"vlan unknown physical network", `{"provider:network_type":"vlan","provider:physical_network":"other"}`,
			"InvalidInput", "Invalid input for operation: physical_network 'other' unknown for VLAN provider network.",
			http.StatusBadRequest},
		{"vlan out of range", `{"provider:network_type":"vlan","provider:physical_network":"public",` +
			`"provider:segmentation_id":4095}`, "InvalidInput",
			"Invalid input for operation: segmentation_id out of range (1 through 4094).", http.StatusBadRequest},
		{"vlan without physical network", `{"provider:network_type":"vlan","provider:segmentation_id":5}`,
			"InvalidInput", "Invalid input for operation: segmentation_id requires physical_network for VLAN " +
				"provider network.", http.StatusBadRequest},
		{"vlan without range", `{"provider:network_type":"vlan","provider:physical_network":"public"}`,
			"NoNetworkAvailable", "Unable to create the network. No project network is available for allocation.",
			http.StatusServiceUnavailable},
		{"local physical network", `{"provider:network_type":"local","provider:physical_network":"public"}`,
			"InvalidInput", "Invalid input for operation: physical_network prohibited for local provider network.",
			http.StatusBadRequest},
		{"local segmentation", `{"provider:network_type":"local","provider:segmentation_id":3}`,
			"InvalidInput", "Invalid input for operation: segmentation_id prohibited for local provider network.",
			http.StatusBadRequest},
		{"geneve physical network", `{"provider:network_type":"geneve","provider:physical_network":"public"}`,
			"InvalidInput", "Invalid input for operation: provider:physical_network specified for geneve network.",
			http.StatusBadRequest},
		{"geneve in use", `{"provider:network_type":"geneve","provider:segmentation_id":1}`,
			"TunnelIdInUse", "Unable to create the network. The tunnel ID 1 is in use.", http.StatusConflict},
	} {
		t.Run(test.name, func(t *testing.T) {
			status, body := networkPolicySend(t, instance, http.MethodPost, networksPath,
				`{"network":`+test.body+`}`, admin)

			assert.Equal(t, test.status, status)
			assert.JSONEq(t, neutronErrorBody(test.kind, test.message), string(body))
		})
	}
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/plugins/ml2/managers.py#L223-L249
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/plugins/ml2/plugin.py#L1178-L1227
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/plugins/ml2/drivers/helpers.py#L84-L98
func TestNetworkProviderCreateWire(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	create := func(body string) (int, []byte) {
		return networkPolicySend(t, instance, http.MethodPost, networksPath, `{"network":`+body+`}`, admin)
	}

	geneveStatus, geneve := create(`{"provider:network_type":"geneve","provider:segmentation_id":"100"}`)
	allocatedStatus, allocated := create(`{"provider:network_type":"geneve"}`)
	vlanStatus, vlan := create(`{"provider:network_type":"vlan","provider:physical_network":"public",` +
		`"provider:segmentation_id":100}`)
	duplicateStatus, duplicate := create(`{"provider:network_type":"vlan","provider:physical_network":"public",` +
		`"provider:segmentation_id":100}`)
	localStatus, local := create(`{"provider:network_type":"local"}`)

	require.Equal(t, http.StatusCreated, geneveStatus, "%s", geneve)
	require.Equal(t, http.StatusCreated, allocatedStatus, "%s", allocated)
	require.Equal(t, http.StatusCreated, vlanStatus, "%s", vlan)
	require.Equal(t, http.StatusCreated, localStatus, "%s", local)
	assert.Equal(t, providerView("geneve", "", float64(100), 1442), providerNetworkView(t, geneve))
	assert.Equal(t, providerView("geneve", "", float64(2), 1442), providerNetworkView(t, allocated))
	assert.Equal(t, providerView("vlan", "public", float64(100), 1500), providerNetworkView(t, vlan))
	assert.Equal(t, providerView("local", nil, nil, 1500), providerNetworkView(t, local))
	assert.Equal(t, http.StatusConflict, duplicateStatus)
	assert.JSONEq(t, neutronErrorBody("VlanIdInUse",
		"Unable to create the network. The VLAN 100 on physical network public is in use."), string(duplicate))
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/plugins/ml2/plugin.py#L1056-L1120
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/plugins/ml2/managers.py#L251-L275
func TestNetworkProviderUpdateWire(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	vlanID := createPolicyNetworkResource(t, instance, networksPath, `{"network":{"provider:network_type":"vlan",`+
		`"provider:physical_network":"public","provider:segmentation_id":100}}`, admin)
	update := func(path, body string) (int, []byte) {
		return networkPolicySend(t, instance, http.MethodPut, networksPath+"/"+path, `{"network":`+body+`}`, admin)
	}

	movedStatus, moved := update(vlanID, `{"provider:segmentation_id":200}`)
	sameStatus, same := update(vlanID, `{"provider:segmentation_id":200}`)
	rangeStatus, outOfRange := update(vlanID, `{"provider:segmentation_id":5000}`)
	zeroStatus, zero := update(vlanID, `{"provider:segmentation_id":0,"provider:network_type":"vlan"}`)
	typeStatus, changedType := update(vlanID, `{"provider:network_type":"geneve"}`)
	geneveStatus, geneve := update(fixtureNetworkID, `{"provider:segmentation_id":300}`)
	physicalStatus, physical := update(fixtureNetworkID, `{"provider:physical_network":"","name":"kept"}`)

	require.Equal(t, http.StatusOK, movedStatus, "%s", moved)
	assert.Equal(t, providerView("vlan", "public", float64(200), 1500), providerNetworkView(t, moved))
	assert.Equal(t, http.StatusConflict, sameStatus)
	assert.JSONEq(t, neutronErrorBody("VlanIdInUse",
		"Unable to create the network. The VLAN 200 on physical network public is in use."), string(same))
	assert.Equal(t, http.StatusBadRequest, rangeStatus)
	assert.JSONEq(t, neutronErrorBody("InvalidInput",
		"Invalid input for operation: segmentation_id out of range (1 through 4094)."), string(outOfRange))
	assert.Equal(t, http.StatusOK, zeroStatus, "%s", zero)
	assert.Equal(t, providerView("vlan", "public", float64(200), 1500), providerNetworkView(t, zero))
	assert.Equal(t, http.StatusBadRequest, typeStatus)
	assert.JSONEq(t, neutronErrorBody("InvalidInput", "Invalid input for operation: Plugin does not support "+
		"updating the following provider network attributes: provider:network_type, provider:physical_network."),
		string(changedType))
	assert.Equal(t, http.StatusBadRequest, geneveStatus)
	assert.JSONEq(t, neutronErrorBody("InvalidInput",
		"Invalid input for operation: Only VLAN type networks can be updated.."), string(geneve))
	assert.Equal(t, http.StatusOK, physicalStatus, "%s", physical)
	assert.Contains(t, string(physical), `"name":"kept"`)
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/conf/policies/network.py#L139-L180
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/policy.py#L122-L134
func TestNetworkProviderWritesRequireAdminWire(t *testing.T) {
	instance := startServer(t, "")
	owner := authenticate(t, instance)

	createStatus, created := networkPolicySend(t, instance, http.MethodPost, networksPath,
		`{"network":{"provider:network_type":"geneve","provider:segmentation_id":9}}`, owner.Token())
	updateStatus, updated := networkPolicySend(t, instance, http.MethodPut, networksPath+"/"+fixtureNetworkID,
		`{"network":{"provider:segmentation_id":9}}`, owner.Token())

	assert.Equal(t, http.StatusForbidden, createStatus)
	assert.JSONEq(t, neutronPolicyRefusal("((rule:create_network and rule:create_network:provider:network_type) "+
		"and rule:create_network:provider:segmentation_id)"), string(created))
	assert.Equal(t, http.StatusForbidden, updateStatus)
	assert.JSONEq(t, neutronPolicyRefusal(
		"(rule:update_network and rule:update_network:provider:segmentation_id)"), string(updated))
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/db_base_plugin_v2.py#L140-L161
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/api/api_common.py#L95-L118
func TestNetworkProviderFiltersWire(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	vlanID := createPolicyNetworkResource(t, instance, networksPath, `{"network":{"provider:network_type":"vlan",`+
		`"provider:physical_network":"public","provider:segmentation_id":100}}`, admin)
	list := func(query string) []string {
		status, body := networkPolicySend(t, instance, http.MethodGet, networksPath+"?"+query, "", admin)
		require.Equal(t, http.StatusOK, status, "%s", body)
		return listedIDs(t, body, "networks")
	}

	byType := list("provider:network_type=vlan&provider:network_type=flat")
	byPhysical := list("provider:physical_network=public")
	byEmptyPhysical := list("provider:physical_network=")
	bySegment := list("provider:segmentation_id=" + url.QueryEscape(" 100 "))
	invalidStatus, invalid := networkPolicySend(t, instance, http.MethodGet,
		networksPath+"?provider:segmentation_id=x", "", admin)

	assert.ElementsMatch(t, []string{vlanID, externalNetworkID}, byType)
	assert.ElementsMatch(t, []string{vlanID, externalNetworkID}, byPhysical)
	assert.Equal(t, []string{fixtureNetworkID}, byEmptyPhysical)
	assert.Equal(t, []string{vlanID}, bySegment)
	assert.Equal(t, http.StatusBadRequest, invalidStatus)
	assert.JSONEq(t, neutronErrorBody("InvalidInput", "Invalid input for operation: 'x' is not an integer."),
		string(invalid))
}
