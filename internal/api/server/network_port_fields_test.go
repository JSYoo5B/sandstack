package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/api/v2/base.py#L290-L345
func TestNeutronPortFieldsSelectRequestedAttributes(t *testing.T) {
	wire := newNeutronWire(t)
	network := wire.createNetwork("port-fields-network")
	created := wire.object(http.MethodPost, portsPath,
		`{"port":{"name":"fields-port","network_id":"`+network["id"].(string)+`"}}`,
		http.StatusCreated, "port")
	id := created["id"].(string)

	status, body := wire.call(http.MethodGet, portsPath+"?name=fields-port&fields=id&fields=name&fields=unknown&fields=", "")
	require.Equal(t, http.StatusOK, status)
	assert.JSONEq(t, `{"ports":[{"id":"`+id+`","name":"fields-port"}]}`, string(body))

	status, body = wire.call(http.MethodGet, portsPath+"/"+id+"?fields=network_id&fields=admin_state_up", "")
	require.Equal(t, http.StatusOK, status)
	assert.JSONEq(t, `{"port":{"network_id":"`+network["id"].(string)+`","admin_state_up":true}}`, string(body))

	status, body = wire.call(http.MethodGet, portsPath+"/"+id+"?fields=unknown", "")
	require.Equal(t, http.StatusOK, status)
	assert.JSONEq(t, `{"port":{}}`, string(body))

	status, _ = wire.call(http.MethodGet, portsPath+"/"+id+"?unknown=x", "")
	assert.Equal(t, http.StatusBadRequest, status)
}
