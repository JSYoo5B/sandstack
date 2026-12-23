package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/address_group_db.py#L181-L189
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/db_base_plugin_v2.py#L1466-L1472
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/objects/qos/policy.py#L220-L233
func TestSharedNetworkingObjectDeletionWire(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	owner := authenticate(t, instance).Token()
	provider := authenticateSecond(t, instance)
	target := provider.Token()
	targetProject := tokenProjectID(t, provider)
	admin := issueAdminToken(t, instance, "").ID
	const base = "/network/v2.0/"
	create := func(collection, body, token string) string {
		return createPolicyNetworkResource(t, instance, base+collection, body, token)
	}
	objects := []struct {
		objectType, collection, body, creator, rule string
		status                                      int
		id                                          string
	}{
		{"security_group", "security-groups", `{"security_group":{"name":"s"}}`, owner,
			"delete_security_group", http.StatusConflict, ""},
		{"address_group", "address-groups", `{"address_group":{"addresses":[]}}`, owner,
			"delete_address_group", http.StatusConflict, ""},
		{"network", "networks", `{"network":{}}`, owner, "delete_network", http.StatusConflict, ""},
		{"qos_policy", "qos/policies", `{"policy":{}}`, admin, "delete_policy", http.StatusConflict, ""},
		{"address_scope", "address-scopes", `{"address_scope":{"ip_version":4}}`, owner,
			"delete_address_scope", http.StatusNoContent, ""},
		{"subnetpool", "subnetpools", `{"subnetpool":{"name":"p","prefixes":["10.41.0.0/16"]}}`, owner,
			"delete_subnetpool", http.StatusNoContent, ""},
	}
	for i := range objects {
		object := &objects[i]
		object.id = create(object.collection, object.body, object.creator)
		create("rbac-policies", `{"rbac_policy":{"object_type":"`+object.objectType+`","object_id":"`+object.id+
			`","action":"access_as_shared","target_tenant":"`+targetProject+`"}}`, object.creator)
	}
	for _, object := range objects {
		status, body := networkPolicySend(t, instance, http.MethodDelete,
			base+object.collection+"/"+object.id, "", target)

		assert.Equal(t, http.StatusForbidden, status, object.objectType)
		assert.JSONEq(t, neutronPolicyRefusal("rule:"+object.rule), string(body), object.objectType)
	}

	network := create("networks", `{"network":{"qos_policy_id":"`+objects[3].id+`"}}`, target)
	create("subnets", `{"subnet":{"network_id":"`+network+`","ip_version":4,"prefixlen":24,`+
		`"subnetpool_id":"`+objects[5].id+`"}}`, target)
	create("ports", `{"port":{"network_id":"`+network+`","security_groups":["`+objects[0].id+`"]}}`, target)
	create("ports", `{"port":{"network_id":"`+objects[2].id+`"}}`, target)
	group := create("security-groups", `{"security_group":{"name":"own"}}`, target)
	create("security-group-rules", `{"security_group_rule":{"security_group_id":"`+group+
		`","direction":"ingress","remote_address_group_id":"`+objects[1].id+`"}}`, target)
	create("subnetpools", `{"subnetpool":{"name":"t","prefixes":["10.42.0.0/16"],`+
		`"address_scope_id":"`+objects[4].id+`"}}`, target)

	for _, object := range objects {
		status, body := networkPolicySend(t, instance, http.MethodDelete,
			base+object.collection+"/"+object.id, "", object.creator)

		require.Equal(t, object.status, status, "%s: %s", object.objectType, body)
	}
}
