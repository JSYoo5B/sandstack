package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
)

// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/extensions/stdattrs_common.py
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/extensions/tagging.py#L60-L69
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/api/v2/base.py#L760-L772
func TestStandardAttributesAreReadOnlyOnTrunksAndAddressGroupsWire(t *testing.T) {
	instance := startServer(t, "")
	token := authenticate(t, instance).Token()
	group := createPolicyNetworkResource(t, instance, addressGroupsPath, `{"address_group":{}}`, token)
	port := createPolicyNetworkResource(t, instance, portsPath,
		`{"port":{"network_id":"`+fixtureNetworkID+`"}}`, token)
	trunksPath := networkPath + "/v2.0/trunks"
	trunk := createPolicyNetworkResource(t, instance, trunksPath, `{"trunk":{"port_id":"`+port+`"}}`, token)

	for _, resource := range []struct {
		name, collection, id, required string
		attributes                     map[string]string
	}{
		{"address_group", addressGroupsPath, group, "", map[string]string{
			"created_at": `"2026-01-01T00:00:00Z"`, "updated_at": `"2026-01-01T00:00:00Z"`, "revision_number": "3",
		}},
		{"trunk", trunksPath, trunk, `"port_id":"` + port + `",`, map[string]string{
			"created_at": `"2026-01-01T00:00:00Z"`, "updated_at": `"2026-01-01T00:00:00Z"`, "revision_number": "3",
			"tags": `["blue"]`,
		}},
	} {
		for attribute, value := range resource.attributes {
			t.Run(resource.name+" "+attribute, func(t *testing.T) {
				createStatus, created := networkPolicySend(t, instance, http.MethodPost, resource.collection,
					`{"`+resource.name+`":{`+resource.required+`"`+attribute+`":`+value+`}}`, token)
				updateStatus, updated := networkPolicySend(t, instance, http.MethodPut,
					resource.collection+"/"+resource.id,
					`{"`+resource.name+`":{"`+attribute+`":`+value+`}}`, token)

				assert.Equal(t, http.StatusBadRequest, createStatus)
				assert.JSONEq(t, neutronError("HTTPBadRequest",
					"Attribute '"+attribute+"' not allowed in POST"), string(created))
				assert.Equal(t, http.StatusBadRequest, updateStatus)
				assert.JSONEq(t, neutronError("HTTPBadRequest",
					"Cannot update read-only attribute "+attribute), string(updated))
			})
		}
	}

	unknownStatus, unknown := networkPolicySend(t, instance, http.MethodPut, addressGroupsPath+"/"+group,
		`{"address_group":{"tags":[]}}`, token)
	assert.Equal(t, http.StatusBadRequest, unknownStatus)
	assert.JSONEq(t, neutronError("HTTPBadRequest", "Unrecognized attribute(s) 'tags'"), string(unknown))
}
