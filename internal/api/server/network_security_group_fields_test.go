package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/api/v2/base.py#L290-L345
func TestNeutronSecurityGroupFieldsSelectRequestedAttributes(t *testing.T) {
	wire := newNeutronWire(t)
	group := wire.object(http.MethodPost, securityGroupsPath,
		`{"security_group":{"name":"fields-group","description":"d"}}`, http.StatusCreated, "security_group")
	groupID := group["id"].(string)
	rule := wire.object(http.MethodPost, securityGroupRulesPath,
		`{"security_group_rule":{"security_group_id":"`+groupID+`","direction":"ingress","ethertype":"IPv4","protocol":"tcp","port_range_min":22,"port_range_max":22}}`,
		http.StatusCreated, "security_group_rule")
	ruleID := rule["id"].(string)

	status, body := wire.call(http.MethodGet, securityGroupsPath+"?name=fields-group&fields=id&fields=name&fields=unknown&fields=", "")
	require.Equal(t, http.StatusOK, status)
	assert.JSONEq(t, `{"security_groups":[{"id":"`+groupID+`","name":"fields-group"}]}`, string(body))

	status, body = wire.call(http.MethodGet, securityGroupsPath+"/"+groupID+"?fields=description&fields=stateful", "")
	require.Equal(t, http.StatusOK, status)
	assert.JSONEq(t, `{"security_group":{"description":"d","stateful":true}}`, string(body))

	status, body = wire.call(http.MethodGet, securityGroupsPath+"/"+groupID+"?fields=unknown", "")
	require.Equal(t, http.StatusOK, status)
	assert.JSONEq(t, `{"security_group":{}}`, string(body))

	status, body = wire.call(http.MethodGet, securityGroupRulesPath+"?id="+ruleID+"&fields=id&fields=port_range_min", "")
	require.Equal(t, http.StatusOK, status)
	assert.JSONEq(t, `{"security_group_rules":[{"id":"`+ruleID+`","port_range_min":22}]}`, string(body))

	status, body = wire.call(http.MethodGet, securityGroupRulesPath+"/"+ruleID+"?fields=protocol&fields=direction", "")
	require.Equal(t, http.StatusOK, status)
	assert.JSONEq(t, `{"security_group_rule":{"protocol":"tcp","direction":"ingress"}}`, string(body))

	status, _ = wire.call(http.MethodGet, securityGroupsPath+"/"+groupID+"?name=x", "")
	assert.Equal(t, http.StatusBadRequest, status)
	status, _ = wire.call(http.MethodGet, securityGroupRulesPath+"/"+ruleID+"?name=x", "")
	assert.Equal(t, http.StatusBadRequest, status)
}
