package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/mtu"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/networks"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func networkMTU(t *testing.T, body []byte) any {
	t.Helper()
	var envelope map[string]map[string]any
	require.NoError(t, json.Unmarshal(body, &envelope), "%s", body)
	return envelope["network"]["mtu"]
}

// https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/definitions/network_mtu_writable.py#L25-L82
// https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/converters.py#L61-L76
// https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/validators/__init__.py#L1345-L1366
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/plugins/ml2/plugin.py#L1178-L1228
func TestNetworkMTUCreateWire(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	owner := authenticate(t, instance).Token()
	create := func(body, token string) (int, []byte) {
		return networkPolicySend(t, instance, http.MethodPost, networksPath, `{"network":`+body+`}`, token)
	}

	ownedStatus, owned := create(`{"mtu":"1400"}`, owner)
	zeroStatus, zero := create(`{"mtu":0}`, owner)
	vlanStatus, vlan := create(`{"mtu":1500,"provider:network_type":"vlan","provider:physical_network":"public",`+
		`"provider:segmentation_id":20}`, admin)
	localStatus, local := create(`{"mtu":9000,"provider:network_type":"local"}`, admin)

	require.Equal(t, http.StatusCreated, ownedStatus, "%s", owned)
	require.Equal(t, http.StatusCreated, zeroStatus, "%s", zero)
	require.Equal(t, http.StatusCreated, vlanStatus, "%s", vlan)
	require.Equal(t, http.StatusBadRequest, localStatus, "%s", local)
	assert.Equal(t, 1400.0, networkMTU(t, owned))
	assert.Equal(t, 1442.0, networkMTU(t, zero))
	assert.Equal(t, 1500.0, networkMTU(t, vlan))
	assert.JSONEq(t, neutronErrorBody("InvalidInput",
		"Invalid input for operation: Requested MTU is too big, maximum is 1500."), string(local))

	for _, test := range []struct {
		name, body, kind, message string
	}{
		{"geneve too big", `{"mtu":1443}`, "InvalidInput",
			"Invalid input for operation: Requested MTU is too big, maximum is 1442."},
		{"vlan too big", `{"mtu":1501,"provider:network_type":"vlan","provider:physical_network":"public",` +
			`"provider:segmentation_id":10}`, "InvalidInput",
			"Invalid input for operation: Requested MTU is too big, maximum is 1500."},
		{"negative", `{"mtu":-1}`, "HTTPBadRequest", "Invalid input for mtu. Reason: '-1' should be non-negative."},
		{"not integer", `{"mtu":"big"}`, "InvalidInput", "Invalid input for operation: 'big' is not an integer."},
		{"null", `{"mtu":null}`, "InvalidInput", "Invalid input for operation: 'None' is not an integer."},
	} {
		t.Run(test.name, func(t *testing.T) {
			status, body := create(test.body, admin)

			assert.Equal(t, http.StatusBadRequest, status)
			assert.JSONEq(t, neutronErrorBody(test.kind, test.message), string(body))
		})
	}
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/db_base_plugin_v2.py#L553-L584
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/plugins/ml2/plugin.py#L1347-L1350
// https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/exceptions/__init__.py#L839-L846
func TestNetworkMTUUpdateWire(t *testing.T) {
	instance := startServer(t, "")
	owner := authenticate(t, instance).Token()
	networkID := createPolicyNetworkResource(t, instance, networksPath, `{"network":{"name":"mtu"}}`, owner)
	createPolicyNetworkResource(t, instance, networkPolicySubnetsPath,
		`{"subnet":{"network_id":"`+networkID+`","cidr":"10.40.0.0/24","ip_version":4}}`, owner)
	update := func(body string) (int, []byte) {
		return networkPolicySend(t, instance, http.MethodPut, networksPath+"/"+networkID,
			`{"network":`+body+`}`, owner)
	}

	loweredStatus, lowered := update(`{"mtu":1280}`)
	tooBigStatus, tooBig := update(`{"mtu":1443}`)
	conflictStatus, conflict := update(`{"mtu":67}`)
	zeroStatus, zero := update(`{"mtu":0}`)
	restoredStatus, restored := update(`{"mtu":1442}`)

	require.Equal(t, http.StatusOK, loweredStatus, "%s", lowered)
	assert.Equal(t, 1280.0, networkMTU(t, lowered))
	assert.Equal(t, http.StatusBadRequest, tooBigStatus)
	assert.JSONEq(t, neutronErrorBody("InvalidInput",
		"Invalid input for operation: Requested MTU is too big, maximum is 1442."), string(tooBig))
	assert.Equal(t, http.StatusConflict, conflictStatus)
	assert.JSONEq(t, neutronErrorBody("NetworkMTUSubnetConflict",
		"MTU of "+networkID+" is not valid, subnet requires a minimum of 68"), string(conflict))
	assert.Equal(t, http.StatusConflict, zeroStatus)
	assert.JSONEq(t, string(conflict), string(zero))
	require.Equal(t, http.StatusOK, restoredStatus, "%s", restored)
	assert.Equal(t, 1442.0, networkMTU(t, restored))
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/extensions/netmtu_writable.py#L17-L20
func TestGophercloudWritesNetworkMTU(t *testing.T) {
	instance := startServer(t, "")
	client, err := openstack.NewNetworkV2(authenticate(t, instance), gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	type mtuNetwork struct {
		networks.Network
		mtu.NetworkMTUExt
	}

	writable, writableErr := extensions.Get(t.Context(), client, "net-mtu-writable").Extract()
	var created mtuNetwork
	createErr := networks.Create(t.Context(), client, mtu.CreateOptsExt{
		CreateOptsBuilder: networks.CreateOpts{Name: "mtu"}, MTU: 1400,
	}).ExtractInto(&created)
	var updated mtuNetwork
	updateErr := networks.Update(t.Context(), client, created.ID, mtu.UpdateOptsExt{
		UpdateOptsBuilder: networks.UpdateOpts{}, MTU: 1300,
	}).ExtractInto(&updated)
	tooBigErr := networks.Update(t.Context(), client, created.ID, mtu.UpdateOptsExt{
		UpdateOptsBuilder: networks.UpdateOpts{}, MTU: 9000,
	}).Err

	require.NoError(t, writableErr)
	assert.Equal(t, "Network MTU (writable)", writable.Name)
	require.NoError(t, createErr)
	assert.Equal(t, 1400, created.MTU)
	require.NoError(t, updateErr)
	assert.Equal(t, 1300, updated.MTU)
	assert.True(t, gophercloud.ResponseCodeIs(tooBigErr, http.StatusBadRequest))
}

// https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/definitions/network_mtu_writable.py#L57-L65
// https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/converters.py#L61-L76
func TestNetworkMTUListFilterAndSortWire(t *testing.T) {
	instance := startServer(t, "")
	owner := authenticate(t, instance).Token()
	create := func(body string) {
		createPolicyNetworkResource(t, instance, networksPath, `{"network":`+body+`}`, owner)
	}
	create(`{"name":"low","mtu":1300}`)
	create(`{"name":"mid","mtu":1400}`)
	create(`{"name":"default"}`)
	list := func(query string) (int, []byte) {
		return networkPolicySend(t, instance, http.MethodGet, networksPath+"?"+query, "", owner)
	}
	names := func(body []byte) []string {
		var envelope struct {
			Networks []struct {
				Name string `json:"name"`
			} `json:"networks"`
		}
		require.NoError(t, json.Unmarshal(body, &envelope), "%s", body)
		var result []string
		for _, network := range envelope.Networks {
			result = append(result, network.Name)
		}
		return result
	}

	for _, test := range []struct {
		query string
		want  []string
	}{
		{"mtu=1400", []string{"mid"}},
		{"mtu=1300&mtu=1400&sort_key=mtu&sort_dir=asc", []string{"low", "mid"}},
		{"mtu=%2B1400", []string{"mid"}},
		{"mtu=1500", []string{"public"}},
		{"mtu=1501", nil},
		{"sort_key=mtu&sort_dir=asc&name=low&name=mid&name=default", []string{"low", "mid", "default"}},
		{"sort_key=mtu&sort_dir=desc&name=low&name=mid&name=default", []string{"default", "mid", "low"}},
	} {
		t.Run(test.query, func(t *testing.T) {
			status, body := list(test.query)

			require.Equal(t, http.StatusOK, status, "%s", body)
			assert.Equal(t, test.want, names(body))
		})
	}

	status, body := list("mtu=big")
	assert.Equal(t, http.StatusBadRequest, status)
	assert.JSONEq(t, neutronErrorBody("InvalidInput", "Invalid input for operation: 'big' is not an integer."), string(body))
}
