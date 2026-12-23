package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
)

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/plugins/ml2/plugin.py#L1262-L1280
func TestNetworkVLANAttributesWire(t *testing.T) {
	instance := startServer(t, "")
	token := authenticate(t, instance).Token()
	admin := issueAdminToken(t, instance, "").ID
	const path = "/network/v2.0/networks"
	create := func(body, token string) (int, []byte) {
		return networkPolicySend(t, instance, http.MethodPost, path, `{"network":`+body+`}`, token)
	}

	status, body := create(`{"vlan_transparent":"true"}`, token)
	bothStatus, both := create(`{"vlan_transparent":true,"qinq":true}`, token)
	qinqStatus, qinq := create(`{"qinq":true}`, token)
	vlanStatus, vlan := create(`{"qinq":true,"provider:network_type":"vlan",`+
		`"provider:physical_network":"public","provider:segmentation_id":100}`, admin)
	_, listed := networkPolicySend(t, instance, http.MethodGet, path+"?vlan_transparent=true", "", token)

	assert.Equal(t, http.StatusCreated, status, "%s", body)
	assert.Contains(t, string(body), `"vlan_transparent":true`)
	assert.Contains(t, string(body), `"qinq":false`)
	assert.Equal(t, http.StatusBadRequest, bothStatus)
	assert.JSONEq(t, neutronError("BadRequest", "Bad network request: Attributes 'vlan_transparent' "+
		"and 'qinq' can not be set to True for the same network.."), string(both))
	assert.Equal(t, http.StatusBadRequest, qinqStatus)
	assert.JSONEq(t, neutronError("VlanQinqDriverError", "Backend does not support VLAN QinQ."), string(qinq))
	assert.Equal(t, http.StatusCreated, vlanStatus, "%s", vlan)
	assert.Contains(t, string(listed), `"vlan_transparent":true`)
	assert.NotContains(t, string(listed), `"vlan_transparent":false`)
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/services/l3_router/service_providers/driver_controller.py#L302-L320
func TestRouterHAWire(t *testing.T) {
	instance := startServer(t, "")
	member := authenticate(t, instance).Token()
	admin := issueAdminToken(t, instance, "").ID
	create := func(body, token string) (int, []byte) {
		return networkPolicySend(t, instance, http.MethodPost, routersPath, `{"router":`+body+`}`, token)
	}

	memberStatus, plain := create(`{}`, member)
	forbiddenStatus, _ := create(`{"ha":true}`, member)
	enabledStatus, enabled := create(`{"ha":true}`, admin)
	disabledStatus, disabled := create(`{"ha":false}`, admin)

	assert.Equal(t, http.StatusCreated, memberStatus)
	assert.NotContains(t, string(plain), `"ha"`)
	assert.Equal(t, http.StatusForbidden, forbiddenStatus)
	assert.Equal(t, http.StatusCreated, enabledStatus, "%s", enabled)
	assert.Contains(t, string(enabled), `"ha":true`)
	assert.Equal(t, http.StatusBadRequest, disabledStatus)
	assert.JSONEq(t, neutronError("InvalidInput",
		"Invalid input for operation: Provider ovn does not support ha=False."), string(disabled))
}
