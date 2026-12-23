package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/plugins/ml2/plugin.py#L485-L495
func TestPortMACChangeRefusedOnBoundPortWire(t *testing.T) {
	instance := startServer(t, "")
	token := issueAdminToken(t, instance, "").ID
	send := func(method, path, body string, want int) []byte {
		status, data := networkPolicySend(t, instance, method, networkPath+"/v2.0"+path, body, token)
		require.Equal(t, want, status, "%s", data)
		return data
	}
	var network struct {
		Network struct {
			ID string `json:"id"`
		} `json:"network"`
	}
	require.NoError(t, json.Unmarshal(
		send(http.MethodPost, "/networks", `{"network":{"name":"mac"}}`, http.StatusCreated), &network))
	var port struct {
		Port struct {
			ID  string `json:"id"`
			MAC string `json:"mac_address"`
		} `json:"port"`
	}
	require.NoError(t, json.Unmarshal(send(http.MethodPost, "/ports",
		`{"port":{"network_id":"`+network.Network.ID+`","binding:host_id":"sandstack"}}`,
		http.StatusCreated), &port))
	path := "/ports/" + port.Port.ID

	refused := send(http.MethodPut, path, `{"port":{"mac_address":"02:aa:bb:cc:dd:01"}}`, http.StatusConflict)
	send(http.MethodPut, path, `{"port":{"mac_address":null}}`, http.StatusConflict)
	send(http.MethodPut, path, `{"port":{"mac_address":"`+port.Port.MAC+`"}}`, http.StatusOK)

	assert.Equal(t, wireNeutronError{Type: "PortBound", Message: "Unable to complete operation on port " +
		port.Port.ID + ", port is already bound, port type: ovs, old_mac " + port.Port.MAC +
		", new_mac 02:aa:bb:cc:dd:01."}, decodeNeutronError(t, refused))
}
