package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
)

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/api/v2/base.py
func TestNeutronAttributeRefusalWire(t *testing.T) {
	instance := startServer(t, "")
	token := authenticate(t, instance).Token()
	networkID := createPolicyNetworkResource(t, instance, networksPath, `{"network":{}}`, token)
	routerID := createPolicyNetworkResource(t, instance, routersPath, `{"router":{}}`, token)

	for _, test := range []struct{ method, path, body, message string }{
		{http.MethodPost, networksPath, `{"network":{"status":"ACTIVE"}}`, "Attribute 'status' not allowed in POST"},
		{http.MethodPut, networksPath + "/" + networkID, `{"network":{"subnets":[]}}`,
			"Cannot update read-only attribute subnets"},
		{http.MethodPost, networkPolicySubnetsPath, `{"subnet":{"colour":"red"}}`, "Unrecognized attribute(s) 'colour'"},
		{http.MethodPost, portsPath, `{"port":{"tags_":[]}}`, "Unrecognized attribute(s) 'tags_'"},
		{http.MethodPost, portsPath, `{"port":{"network_id":"` + networkID + `","binding:vif_type":"ovs"}}`,
			"Attribute 'binding:vif_type' not allowed in POST"},
		{http.MethodPost, routersPath, `{"router":{"routes":[]}}`, "Attribute 'routes' not allowed in POST"},
		{http.MethodPut, routersPath + "/" + routerID, `{"router":{"tenant_id":"x"}}`,
			"Cannot update read-only attribute tenant_id"},
	} {
		status, body := networkPolicySend(t, instance, test.method, test.path, test.body, token)

		assert.Equal(t, http.StatusBadRequest, status, "%s", body)
		assert.JSONEq(t, `{"NeutronError":{"type":"HTTPBadRequest","message":"`+test.message+
			`","detail":""}}`, string(body))
	}
}
