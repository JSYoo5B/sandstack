package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/api/v2/base.py#L241-L254
func TestNeutronRouterMemberActionBodiesWire(t *testing.T) {
	instance := startServer(t, "")
	auth := map[string]string{"X-Auth-Token": authenticate(t, instance).Token()}
	send := func(method, path, body string) (int, string) {
		status, _, response := request(t, instance, method, path, body, auth)
		return status, string(response)
	}
	status, body := send(http.MethodPost, routersPath, `{"router":{"name":"acted"}}`)
	require.Equal(t, http.StatusCreated, status, body)
	id := decodeID(t, []byte(body), "router")
	path := routersPath + "/" + id + "/"
	internal := neutronErrorBody("HTTPInternalServerError",
		"Request Failed: internal server error while processing your request.")
	unnamed := neutronErrorBody("BadRequest", "Bad router request: Either subnet_id or port_id must be specified.")

	for _, action := range []string{
		"add_router_interface", "remove_router_interface", "add_extraroutes", "remove_extraroutes",
	} {
		for _, sent := range []string{`[]`, `"x"`, `5`, `{"router":5}`} {
			status, body = send(http.MethodPut, path+action, sent)

			assert.Equal(t, http.StatusInternalServerError, status, "%s %s", action, sent)
			assert.JSONEq(t, internal, body, "%s %s", action, sent)
		}
	}
	status, body = send(http.MethodPut, path+"add_router_interface", `null`)
	assert.Equal(t, http.StatusBadRequest, status)
	assert.JSONEq(t, unnamed, body)
	status, body = send(http.MethodPut, path+"remove_router_interface", `null`)
	assert.Equal(t, http.StatusInternalServerError, status)
	assert.JSONEq(t, internal, body)

	for _, test := range []struct{ action, routes string }{
		{"add_extraroutes", `[{"destination":"x"}]`},
		{"remove_extraroutes", `[{"destination":"x"}]`},
		{"add_extraroutes", `[{"destination":"x","nexthop":"y"}]`},
		{"add_extraroutes", `null`},
		{"remove_extraroutes", `[5]`},
	} {
		status, body = send(http.MethodPut, path+test.action, `{"router":{"routes":`+test.routes+`}}`)

		assert.Equal(t, http.StatusInternalServerError, status, "%s %s", test.action, test.routes)
		assert.JSONEq(t, internal, body, "%s %s", test.action, test.routes)
	}
	status, body = send(http.MethodPut, path+"remove_extraroutes",
		`{"router":{"routes":[{"destination":"x","nexthop":"y","other":1}]}}`)
	assert.Equal(t, http.StatusOK, status, body)

	status, body = send(http.MethodPut, routersPath+"/"+id, `{"router":{"routes":[{}]}}`)
	assert.Equal(t, http.StatusBadRequest, status)
	assert.Contains(t, body, "Expected keys: {'destination', 'nexthop'} Provided keys: set().")

	for _, action := range []string{"add_external_gateways", "remove_external_gateways"} {
		status, body = send(http.MethodPut, path+action, `{"router":{"external_gateways":[{}]}}`)
		if action == "add_external_gateways" {
			assert.Equal(t, http.StatusOK, status, body)
			continue
		}
		assert.Equal(t, http.StatusInternalServerError, status)
		assert.JSONEq(t, neutronErrorBody("UnableToRemoveGateways",
			"Unable to remove extra gateways from a router "+id), body)
	}
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/l3_attrs_db.py#L32-L54
func TestNeutronRouterMemberActionResponsesWire(t *testing.T) {
	instance := startServer(t, "")
	auth := map[string]string{"X-Auth-Token": authenticate(t, instance).Token()}
	send := func(method, path, body string) map[string]any {
		status, _, response := request(t, instance, method, path, body, auth)
		require.Less(t, status, 300, "%s", response)
		var decoded struct {
			Router map[string]any `json:"router"`
		}
		require.NoError(t, json.Unmarshal(response, &decoded))
		return decoded.Router
	}
	create := func(name string) string {
		return send(http.MethodPost, routersPath, fmt.Sprintf(`{"router":{"name":%q}}`, name))["id"].(string)
	}
	first, second := create("first"), create("second")

	for index, id := range []string{first, second} {
		path := routersPath + "/" + id
		shown := send(http.MethodGet, path, "")
		for _, action := range []string{
			"add_extraroutes", "remove_extraroutes", "add_external_gateways",
			"update_external_gateways", "remove_external_gateways",
		} {
			acted := send(http.MethodPut, path+"/"+action, `{"router":{"routes":[],"external_gateways":[]}}`)

			assert.Equal(t, false, acted["distributed"], action)
			assert.Equal(t, true, acted["ha"], action)
			assert.Equal(t, float64(index+1), acted["ha_vr_id"], action)
			assert.Contains(t, acted, "gw_port_id", action)
			assert.Nil(t, acted["gw_port_id"], action)
			for _, key := range []string{"distributed", "ha", "ha_vr_id", "gw_port_id"} {
				delete(acted, key)
			}
			assert.Equal(t, shown, acted, action)
		}
		assert.NotContains(t, shown, "ha_vr_id")
	}
}
