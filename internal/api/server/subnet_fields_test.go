package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/api/v2/base.py#L290-L345
func TestNeutronSubnetFieldsSelectRequestedAttributes(t *testing.T) {
	wire := newNeutronWire(t)
	network := wire.createNetwork("subnet-fields")
	created := wire.createSubnet(network["id"].(string), "10.92.0.0/24")
	id := created["id"].(string)

	status, body := wire.call(http.MethodGet, subnetsPath+"?network_id="+network["id"].(string)+
		"&fields=id&fields=cidr&fields=unknown&fields=", "")
	require.Equal(t, http.StatusOK, status)
	assert.JSONEq(t, `{"subnets":[{"id":"`+id+`","cidr":"10.92.0.0/24"}]}`, string(body))

	status, body = wire.call(http.MethodGet, subnetsPath+"/"+id+"?fields=ip_version&fields=cidr", "")
	require.Equal(t, http.StatusOK, status)
	assert.JSONEq(t, `{"subnet":{"ip_version":4,"cidr":"10.92.0.0/24"}}`, string(body))

	status, body = wire.call(http.MethodGet, subnetsPath+"/"+id+"?fields=unknown", "")
	require.Equal(t, http.StatusOK, status)
	assert.JSONEq(t, `{"subnet":{}}`, string(body))

	status, _ = wire.call(http.MethodGet, subnetsPath+"/"+id+"?unknown=x", "")
	assert.Equal(t, http.StatusBadRequest, status)
}
