package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type gatewaysWireView struct {
	ID      string `json:"id"`
	BFD     bool   `json:"enable_default_route_bfd"`
	ECMP    bool   `json:"enable_default_route_ecmp"`
	Primary *struct {
		NetworkID string `json:"network_id"`
		FixedIPs  []struct {
			IPAddress string `json:"ip_address"`
		} `json:"external_fixed_ips"`
	} `json:"external_gateway_info"`
	Gateways []struct {
		NetworkID string `json:"network_id"`
		FixedIPs  []struct {
			IPAddress string `json:"ip_address"`
		} `json:"external_fixed_ips"`
	} `json:"external_gateways"`
}

func decodeGateways(t *testing.T, data []byte) gatewaysWireView {
	t.Helper()
	var body struct {
		Router gatewaysWireView `json:"router"`
	}
	require.NoError(t, json.Unmarshal(data, &body), "%s", data)
	return body.Router
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/l3_extra_gws_db.py#L108-L654
func TestExternalGatewayActionsWire(t *testing.T) {
	instance := startServer(t, "")
	token := authenticate(t, instance).Token()
	id := createPolicyNetworkResource(t, instance, routersPath, `{"router":{}}`, token)
	path := routersPath + "/" + id
	send := func(action, gateways string) (int, []byte) {
		return networkPolicySend(t, instance, http.MethodPut, path+"/"+action,
			`{"router":{"external_gateways":`+gateways+`}}`, token)
	}
	gateway := `{"network_id":"` + externalNetworkID + `"}`

	addStatus, added := send("add_external_gateways", "["+gateway+","+gateway+"]")
	require.Equal(t, http.StatusOK, addStatus, "%s", added)
	two := decodeGateways(t, added)
	require.Len(t, two.Gateways, 2)
	first := two.Gateways[0].FixedIPs[0].IPAddress
	ambiguousStatus, ambiguous := send("remove_external_gateways", "["+gateway+"]")
	removeStatus, removed := send("remove_external_gateways",
		`[{"network_id":"`+externalNetworkID+`","external_fixed_ips":[{"ip_address":"`+first+`"}]}]`)
	updateStatus, updated := send("update_external_gateways", "["+gateway+","+gateway+"]")
	clearStatus, cleared := send("update_external_gateways", "[]")
	emptyStatus, empty := send("remove_external_gateways", "["+gateway+"]")

	require.NotNil(t, two.Primary)
	assert.Equal(t, first, two.Primary.FixedIPs[0].IPAddress)
	assert.Equal(t, http.StatusInternalServerError, ambiguousStatus)
	assert.JSONEq(t, neutronError("UnableToMatchGateways",
		"Unable to match a requested gateway port to existing gateway ports for router "+id), string(ambiguous))
	require.Equal(t, http.StatusOK, removeStatus, "%s", removed)
	left := decodeGateways(t, removed)
	require.Len(t, left.Gateways, 1)
	assert.Equal(t, two.Gateways[1].FixedIPs, left.Gateways[0].FixedIPs)
	assert.Equal(t, left.Gateways[0].FixedIPs, left.Primary.FixedIPs)
	require.Equal(t, http.StatusOK, updateStatus, "%s", updated)
	assert.Len(t, decodeGateways(t, updated).Gateways, 1, "one port matches both entries")
	require.Equal(t, http.StatusOK, clearStatus, "%s", cleared)
	assert.Nil(t, decodeGateways(t, cleared).Primary)
	assert.Empty(t, decodeGateways(t, cleared).Gateways)
	assert.Equal(t, http.StatusInternalServerError, emptyStatus)
	assert.JSONEq(t, neutronError("UnableToRemoveGateways",
		"Unable to remove extra gateways from a router "+id), string(empty))
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/conf/policies/router.py
// https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/definitions/l3_ext_gw_multihoming.py
func TestDefaultRouteAttributesAndGatewayPolicyWire(t *testing.T) {
	instance := startServer(t, "")
	member := authenticate(t, instance).Token()
	admin := issueAdminToken(t, instance, "").ID
	id := createPolicyNetworkResource(t, instance, routersPath, `{"router":{}}`, member)
	path := routersPath + "/" + id

	forbiddenStatus, _ := networkPolicySend(t, instance, http.MethodPut, path,
		`{"router":{"enable_default_route_ecmp":true}}`, member)
	snatStatus, snat := networkPolicySend(t, instance, http.MethodPut, path+"/add_external_gateways",
		`{"router":{"external_gateways":[{"network_id":"`+externalNetworkID+`","enable_snat":false}]}}`, member)
	setStatus, set := networkPolicySend(t, instance, http.MethodPut, path,
		`{"router":{"enable_default_route_ecmp":true,"enable_default_route_bfd":"yes"}}`, admin)
	writeStatus, write := networkPolicySend(t, instance, http.MethodPut, path,
		`{"router":{"external_gateways":[]}}`, admin)

	assert.Equal(t, http.StatusForbidden, forbiddenStatus)
	assert.Equal(t, http.StatusForbidden, snatStatus, "%s", snat)
	require.Equal(t, http.StatusOK, setStatus, "%s", set)
	assert.True(t, decodeGateways(t, set).BFD)
	assert.True(t, decodeGateways(t, set).ECMP)
	assert.Equal(t, http.StatusBadRequest, writeStatus)
	assert.JSONEq(t, neutronError("HTTPBadRequest", "Cannot update read-only attribute external_gateways"),
		string(write))
}
