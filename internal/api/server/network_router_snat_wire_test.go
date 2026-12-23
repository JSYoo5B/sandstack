package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
)

// https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/definitions/router_enable_snat.py
func TestRouterEnableSNATAttributeWire(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	routersPath := networkPath + "/v2.0/routers"
	routerID := createPolicyNetworkResource(t, instance, routersPath, `{"router":{}}`, admin)

	createStatus, create := networkPolicySend(t, instance, http.MethodPost, routersPath,
		`{"router":{"enable_snat":false}}`, admin)
	updateStatus, update := networkPolicySend(t, instance, http.MethodPut, routersPath+"/"+routerID,
		`{"router":{"enable_snat":false}}`, admin)
	_, matched := networkPolicySend(t, instance, http.MethodGet,
		routersPath+"?enable_snat=true&sort_key=enable_snat&sort_dir=asc&fields=id", "", admin)
	_, unmatched := networkPolicySend(t, instance, http.MethodGet, routersPath+"?enable_snat=false", "", admin)

	assert.Equal(t, http.StatusBadRequest, createStatus)
	assert.JSONEq(t, neutronError("HTTPBadRequest", "Attribute 'enable_snat' not allowed in POST"), string(create))
	assert.Equal(t, http.StatusBadRequest, updateStatus)
	assert.JSONEq(t, neutronError("HTTPBadRequest", "Cannot update read-only attribute enable_snat"), string(update))
	assert.JSONEq(t, `{"routers":[{"id":"`+routerID+`"}]}`, string(matched))
	assert.JSONEq(t, `{"routers":[]}`, string(unmatched))
}
