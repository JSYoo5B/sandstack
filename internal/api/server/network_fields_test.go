package server_test

import (
	"encoding/json"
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

	status, _ = wire.call(http.MethodGet, networksPath+"/"+id+"?unknown=x", "")
	assert.Equal(t, http.StatusBadRequest, status)
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/api/v2/base.py#L438-L660
func TestNeutronNetworkWritesIgnoreQueryParameters(t *testing.T) {
	wire := newNeutronWire(t)

	status, body := wire.call(http.MethodPost, networksPath+"?fields=id&unknown=1", `{"network":{"name":"query-write"}}`)
	require.Equal(t, http.StatusCreated, status, "%s", body)
	assert.Contains(t, string(body), `"name":"query-write"`)
	assert.Contains(t, string(body), `"mtu"`)
	id := wire.createNetwork("query-write-2")["id"].(string)

	status, body = wire.call(http.MethodPut, networksPath+"/"+id+"?fields=id", `{"network":{"name":"renamed"}}`)
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.Contains(t, string(body), `"name":"renamed"`)

	status, body = wire.call(http.MethodDelete, networksPath+"/"+id+"?unknown=1", "")
	assert.Equal(t, http.StatusNoContent, status, "%s", body)
}

func TestNeutronSecurityGroupWritesIgnoreQueryParameters(t *testing.T) {
	wire := newNeutronWire(t)

	status, body := wire.call(http.MethodPost, securityGroupsPath+"?fields=id&unknown=1", `{"security_group":{"name":"query-write"}}`)
	require.Equal(t, http.StatusCreated, status, "%s", body)
	assert.Contains(t, string(body), `"name":"query-write"`)
	assert.Contains(t, string(body), `"security_group_rules"`)
	var created struct {
		SecurityGroup struct {
			ID string `json:"id"`
		} `json:"security_group"`
	}
	require.NoError(t, json.Unmarshal(body, &created))

	status, body = wire.call(http.MethodDelete, securityGroupsPath+"/"+created.SecurityGroup.ID+"?unknown=1", "")
	assert.Equal(t, http.StatusNoContent, status, "%s", body)
}
