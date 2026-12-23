package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
)

// https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/attributes.py
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/api/v2/base.py
func TestCreateOwnershipPrecedesAttributeChecksWire(t *testing.T) {
	instance := startServer(t, "")
	member := authenticate(t, instance).Token()
	foreign := neutronError("HTTPBadRequest", "Specifying 'project_id' other than the authenticated project "+
		"in request is not allowed for the current user.")
	mismatch := neutronError("HTTPBadRequest", "'project_id' and 'tenant_id' do not match")

	for _, resource := range []struct{ name, collection string }{
		{"router", "routers"}, {"floatingip", "floatingips"}, {"security_group", "security-groups"},
	} {
		for _, test := range []struct{ name, attributes, want string }{
			{"foreign", `"project_id":"other","unknown":1`, foreign},
			{"mismatch", `"project_id":"a","tenant_id":"b","unknown":1`, mismatch},
		} {
			t.Run(resource.name+" "+test.name, func(t *testing.T) {
				status, body := networkPolicySend(t, instance, http.MethodPost,
					networkPath+"/v2.0/"+resource.collection,
					`{"`+resource.name+`":{`+test.attributes+`}}`, member)

				assert.Equal(t, http.StatusBadRequest, status)
				assert.JSONEq(t, test.want, string(body))
			})
		}
	}
}
