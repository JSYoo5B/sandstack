package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/api/v2/base.py#L290-L345
func TestNeutronRouterFieldsSelectRequestedAttributes(t *testing.T) {
	wire := newNeutronWire(t)
	created := wire.object(http.MethodPost, routersPath,
		`{"router":{"name":"fields-router"}}`, http.StatusCreated, "router")
	id := created["id"].(string)

	status, body := wire.call(http.MethodGet, routersPath+"?name=fields-router&fields=id&fields=name&fields=unknown&fields=", "")
	require.Equal(t, http.StatusOK, status)
	assert.JSONEq(t, `{"routers":[{"id":"`+id+`","name":"fields-router"}]}`, string(body))

	status, body = wire.call(http.MethodGet, routersPath+"/"+id+"?fields=admin_state_up&fields=name", "")
	require.Equal(t, http.StatusOK, status)
	assert.JSONEq(t, `{"router":{"admin_state_up":true,"name":"fields-router"}}`, string(body))

	status, body = wire.call(http.MethodGet, routersPath+"/"+id+"?fields=unknown", "")
	require.Equal(t, http.StatusOK, status)
	assert.JSONEq(t, `{"router":{}}`, string(body))

	status, _ = wire.call(http.MethodGet, routersPath+"/"+id+"?name=x", "")
	assert.Equal(t, http.StatusBadRequest, status)
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/api/v2/base.py#L290-L345
func TestNeutronFloatingIPFieldsSelectRequestedAttributes(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	resources := createFloatingIPResources(t, provider)
	auth := map[string]string{"X-Auth-Token": provider.Token()}
	status, _, response := request(t, instance, http.MethodPost, floatingIPsPath,
		`{"floatingip":{"floating_network_id":"`+resources.externalNetworkID+`","description":"fields-fip"}}`, auth)
	require.Equal(t, http.StatusCreated, status, "%s", response)
	call := func(path string) (int, string) {
		status, _, body := request(t, instance, http.MethodGet, path, "", auth)
		return status, string(body)
	}

	status, body := call(floatingIPsPath + "?description=fields-fip&fields=description&fields=unknown&fields=")
	require.Equal(t, http.StatusOK, status)
	assert.JSONEq(t, `{"floatingips":[{"description":"fields-fip"}]}`, body)

	status, body = call(floatingIPsPath + "?fields=unknown")
	require.Equal(t, http.StatusOK, status)
	assert.JSONEq(t, `{"floatingips":[{}]}`, body)
}

func TestNeutronFloatingIPDetailFieldsAndUnsupportedParameter(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	resources := createFloatingIPResources(t, provider)
	auth := map[string]string{"X-Auth-Token": provider.Token()}
	_, _, response := request(t, instance, http.MethodPost, floatingIPsPath,
		`{"floatingip":{"floating_network_id":"`+resources.externalNetworkID+`","description":"detail-fip"}}`, auth)
	var created struct {
		FloatingIP struct {
			ID string `json:"id"`
		} `json:"floatingip"`
	}
	require.NoError(t, json.Unmarshal(response, &created))
	path := floatingIPsPath + "/" + created.FloatingIP.ID

	status, _, body := request(t, instance, http.MethodGet, path+"?fields=description&fields=status", "", auth)
	require.Equal(t, http.StatusOK, status)
	assert.JSONEq(t, `{"floatingip":{"description":"detail-fip","status":"DOWN"}}`, string(body))

	status, _, _ = request(t, instance, http.MethodGet, path+"?description=x", "", auth)
	assert.Equal(t, http.StatusBadRequest, status)
}
