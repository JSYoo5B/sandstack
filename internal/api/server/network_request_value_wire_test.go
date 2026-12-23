package server_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

// https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/converters.py
func TestNeutronQuotedNumberIsNotAnIntegerWire(t *testing.T) {
	instance := startServer(t, "")
	token := authenticate(t, instance).Token()

	for _, value := range []string{"1.5", "1e3", "1500.0"} {
		status, body := networkPolicySend(t, instance, http.MethodPost, networksPath,
			`{"network":{"mtu":"`+value+`"}}`, token)

		assert.Equal(t, http.StatusBadRequest, status, "%s", body)
		assert.JSONEq(t, `{"NeutronError":{"type":"InvalidInput","message":"Invalid input for operation: '`+value+
			`' is not an integer.","detail":""}}`, string(body))
	}
}

// https://github.com/openstack/oslo.utils/blob/c235a42180fd192aeec6059cb3ed6c49b326f908/oslo_utils/uuidutils.py
func TestNeutronUUIDFormsReachLookupWire(t *testing.T) {
	instance := startServer(t, "")
	token := authenticate(t, instance).Token()
	const id = "11111111222233334444555555555555"

	for _, form := range []string{id, "urn:uuid:" + id, "{" + id + "}"} {
		for _, test := range []struct{ path, body string }{
			{portsPath, `{"port":{"network_id":"` + form + `"}}`},
			{networkPolicySubnetsPath, `{"subnet":{"network_id":"` + form + `","ip_version":4,"cidr":"10.0.0.0/24"}}`},
			{floatingIPsPath, `{"floatingip":{"floating_network_id":"` + form + `"}}`},
		} {
			status, body := networkPolicySend(t, instance, http.MethodPost, test.path, test.body, token)

			assert.Equal(t, http.StatusNotFound, status, "%s", body)
			assert.Contains(t, string(body), `"type":"NetworkNotFound"`)
		}
	}
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/api/v2/base.py#L630-L690
func TestNeutronIgnoresOtherTopLevelKeysWire(t *testing.T) {
	instance := startServer(t, "")
	token := authenticate(t, instance).Token()
	networkID := createPolicyNetworkResource(t, instance, networksPath, `{"network":{},"other":1}`, token)

	for _, test := range []struct{ path, body string }{
		{networkPolicySubnetsPath, `{"subnet":{"network_id":"` + networkID + `","ip_version":4,` +
			`"cidr":"10.0.0.0/24"},"other":1}`},
		{portsPath, `{"port":{"network_id":"` + networkID + `"},"other":1}`},
		{routersPath, `{"router":{},"other":1}`},
		{securityGroupsPath, `{"security_group":{"name":"web"},"other":1}`},
		{networksPath, `{"networks":[{}],"other":1}`},
	} {
		status, body := networkPolicySend(t, instance, http.MethodPost, test.path, test.body, token)

		assert.Equal(t, http.StatusCreated, status, "%s", body)
	}
	status, body := networkPolicySend(t, instance, http.MethodPut, networksPath+"/"+networkID,
		`{"network":{"name":"renamed"},"other":1}`, token)

	assert.Equal(t, http.StatusOK, status, "%s", body)
}

// https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/attributes.py#L148-L237
func TestNeutronExtensionProjectIDLengthWire(t *testing.T) {
	instance := startServer(t, "")
	token := issueAdminToken(t, instance, "").ID
	long := strings.Repeat("a", 256)

	for _, test := range []struct{ path, body, attribute string }{
		{"address-scopes", `{"address_scope":{"tenant_id":"%s","ip_version":4}}`, "tenant_id"},
		{"address-groups", `{"address_group":{"project_id":"%s","addresses":[]}}`, "project_id"},
		{"qos/policies", `{"policy":{"tenant_id":"%s"}}`, "tenant_id"},
		{"security-group-rules", `{"security_group_rule":{"tenant_id":"%s","direction":"ingress",` +
			`"security_group_id":"11111111-2222-3333-4444-555555555555"}}`, "tenant_id"},
	} {
		status, body := networkPolicySend(t, instance, http.MethodPost, networkPath+"/v2.0/"+test.path,
			fmt.Sprintf(test.body, long), token)

		assert.Equal(t, http.StatusBadRequest, status, "%s", body)
		assert.JSONEq(t, `{"NeutronError":{"type":"HTTPBadRequest","message":"Invalid input for `+test.attribute+
			`. Reason: '`+long+`' exceeds maximum length of 255.","detail":""}}`, string(body))
	}
}

// https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/validators/__init__.py#L352-L376
func TestNeutronExtensionNullProjectIDWire(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	member := authenticate(t, instance).Token()

	for _, test := range []struct{ path, body, attribute string }{
		{"address-scopes", `{"address_scope":{"tenant_id":null,"ip_version":4}}`, "tenant_id"},
		{"address-groups", `{"address_group":{"project_id":null,"addresses":[]}}`, "project_id"},
		{"qos/policies", `{"policy":{"tenant_id":null}}`, "tenant_id"},
	} {
		path := networkPath + "/v2.0/" + test.path
		status, body := networkPolicySend(t, instance, http.MethodPost, path, test.body, admin)
		memberStatus, memberBody := networkPolicySend(t, instance, http.MethodPost, path, test.body, member)

		assert.Equal(t, http.StatusBadRequest, status, "%s", body)
		assert.JSONEq(t, `{"NeutronError":{"type":"HTTPBadRequest","message":"Invalid input for `+test.attribute+
			`. Reason: 'None' is not a valid string.","detail":""}}`, string(body))
		assert.NotEqual(t, http.StatusCreated, memberStatus, "%s", memberBody)
	}
}
