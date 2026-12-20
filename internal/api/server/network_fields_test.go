package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/api/v2/base.py#L290-L345
func TestNeutronNetworkFieldsSelectRequestedAttributes(t *testing.T) {
	wire := newNeutronWire(t)
	created := wire.createNetwork("fields-network")
	id := created["id"].(string)

	status, body := wire.call(http.MethodGet, networksPath+"?name=fields-network&fields=id&fields=name&fields=unknown&fields=", "")
	require.Equal(t, http.StatusOK, status)
	assert.JSONEq(t, `{"networks":[{"id":"`+id+`","name":"fields-network"}]}`, string(body))

	status, body = wire.call(http.MethodGet, networksPath+"/"+id+"?fields=project_id&fields=mtu", "")
	require.Equal(t, http.StatusOK, status)
	assert.JSONEq(t, `{"network":{"project_id":"`+created["project_id"].(string)+`","mtu":1442}}`, string(body))

	status, body = wire.call(http.MethodGet, networksPath+"/"+id+"?fields=unknown", "")
	require.Equal(t, http.StatusOK, status)
	assert.JSONEq(t, `{"network":{}}`, string(body))

	status, _ = wire.call(http.MethodGet, networksPath+"/"+id+"?name=x", "")
	assert.Equal(t, http.StatusBadRequest, status)
}
