package server_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/api/v2/base.py#L377-L399
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/pecan_wsgi/hooks/policy_enforcement.py#L71-L146
func TestNetworkRoleRefusalsWire(t *testing.T) {
	instance := startServer(t, "")
	owner := authenticate(t, instance)
	admin := issueAdminToken(t, instance, "").ID
	reader := imagePolicyToken(t, instance, tokenProjectID(t, owner), "reader")
	otherID := createPolicyProject(t, instance, admin, "other")
	stranger := imagePolicyToken(t, instance, otherID, "member")
	sharedWithID := createPolicyProject(t, instance, admin, "tenant")
	tenant := imagePolicyToken(t, instance, sharedWithID, "member")

	root := networkPath + "/v2.0/"
	create := func(token, path, body string) string {
		return createPolicyNetworkResource(t, instance, root+path, body, token)
	}
	network := create(owner.Token(), "networks", `{"network":{}}`)
	subnet := create(owner.Token(), "subnets",
		`{"subnet":{"network_id":"`+network+`","cidr":"10.1.0.0/24","ip_version":4}}`)
	port := create(owner.Token(), "ports", `{"port":{"network_id":"`+network+`"}}`)
	router := create(owner.Token(), "routers", `{"router":{}}`)
	group := create(owner.Token(), "security-groups", `{"security_group":{"name":"g"}}`)
	rule := create(owner.Token(), "security-group-rules",
		`{"security_group_rule":{"security_group_id":"`+group+`","direction":"ingress"}}`)
	scope := create(owner.Token(), "address-scopes", `{"address_scope":{"name":"s","ip_version":4}}`)
	pool := create(owner.Token(), "subnetpools", `{"subnetpool":{"name":"p","prefixes":["10.2.0.0/16"]}}`)
	addresses := create(owner.Token(), "address-groups", `{"address_group":{"name":"a","addresses":[]}}`)
	trunk := create(owner.Token(), "trunks", `{"trunk":{"port_id":"`+
		create(owner.Token(), "ports", `{"port":{"network_id":"`+network+`"}}`)+`"}}`)
	external := create(admin, "networks", `{"network":{"router:external":true}}`)
	create(admin, "subnets", `{"subnet":{"network_id":"`+external+`","cidr":"192.0.2.0/24","ip_version":4}}`)
	address := create(owner.Token(), "floatingips", `{"floatingip":{"floating_network_id":"`+external+`"}}`)
	shared := create(admin, "networks", `{"network":{"shared":true}}`)
	sharedSubnet := create(admin, "subnets",
		`{"subnet":{"network_id":"`+shared+`","cidr":"10.3.0.0/24","ip_version":4}}`)
	sharedScope := create(admin, "address-scopes",
		`{"address_scope":{"name":"s","ip_version":4,"shared":true}}`)
	sharedPool := create(admin, "subnetpools",
		`{"subnetpool":{"name":"p","prefixes":["10.4.0.0/16"],"shared":true}}`)

	rbac := create(owner.Token(), "rbac-policies", `{"rbac_policy":{"object_type":"network",`+
		`"object_id":"`+network+`","action":"access_as_shared","target_tenant":"`+
		sharedWithID+`"}}`)
	qos := create(admin, "qos/policies", `{"policy":{"name":"q"}}`)
	sharedQoS := create(admin, "qos/policies", `{"policy":{"name":"q","shared":true}}`)

	for _, resource := range []struct {
		path, id, member, policy string
		immutable                bool
	}{
		{"networks", network, "network", "network", false},
		{"subnets", subnet, "subnet", "subnet", false},
		{"ports", port, "port", "port", false},
		{"routers", router, "router", "router", false},
		{"security-groups", group, "security_group", "security_group", false},
		{"security-group-rules", rule, "security_group_rule", "security_group_rule", true},
		{"address-scopes", scope, "address_scope", "address_scope", false},
		{"subnetpools", pool, "subnetpool", "subnetpool", false},
		{"address-groups", addresses, "address_group", "address_group", false},
		{"trunks", trunk, "trunk", "trunk", false},
		{"floatingips", address, "floatingip", "floatingip", false},
		{"rbac-policies", rbac, "rbac_policy", "rbac_policy", false},
	} {
		url := root + resource.path + "/" + resource.id
		update := policyRoleUpdate(resource.member)
		t.Run("reader "+resource.path, func(t *testing.T) {
			status, body := networkPolicySend(t, instance, http.MethodGet, url, "", reader)
			assert.Equal(t, http.StatusOK, status, "%s", body)
			if !resource.immutable {
				status, body = networkPolicySend(t, instance, http.MethodPut, url, update, reader)
				assert.Equal(t, http.StatusForbidden, status, "%s", body)
				assert.Contains(t, string(body), "rule:update_"+resource.policy)
			}
			status, body = networkPolicySend(t, instance, http.MethodDelete, url, "", reader)
			assert.Equal(t, http.StatusForbidden, status, "%s", body)
			assert.Contains(t, string(body), "rule:delete_"+resource.policy)
		})
		t.Run("stranger "+resource.path, func(t *testing.T) {
			status, body := networkPolicySend(t, instance, http.MethodGet, url, "", stranger)
			assert.Equal(t, http.StatusNotFound, status, "%s", body)
			if !resource.immutable {
				status, body = networkPolicySend(t, instance, http.MethodPut, url, update, stranger)
				assert.Equal(t, http.StatusNotFound, status, "%s", body)
			}
			status, body = networkPolicySend(t, instance, http.MethodDelete, url, "", stranger)
			assert.Equal(t, http.StatusNotFound, status, "%s", body)
		})
	}

	t.Run("unshared qos policy", func(t *testing.T) {
		url := root + "qos/policies/" + qos

		for _, method := range []string{http.MethodGet, http.MethodDelete} {
			status, body := networkPolicySend(t, instance, method, url, "", stranger)
			assert.Equal(t, http.StatusNotFound, status, "%s %s", method, body)
		}
	})

	t.Run("network owner of another project's port", func(t *testing.T) {
		url := root + "ports/" + create(tenant, "ports", `{"port":{"network_id":"`+network+`"}}`)

		status, body := networkPolicySend(t, instance, http.MethodGet, url, "", reader)
		assert.Equal(t, http.StatusOK, status, "%s", body)
		status, body = networkPolicySend(t, instance, http.MethodPut, url, `{"port":{"name":"x"}}`, owner.Token())
		assert.Equal(t, http.StatusForbidden, status, "%s", body)
		assert.Contains(t, string(body), "rule:update_port")
		status, body = networkPolicySend(t, instance, http.MethodDelete, url, "", reader)
		assert.Equal(t, http.StatusForbidden, status, "%s", body)
		assert.Contains(t, string(body), "rule:delete_port")
		status, body = networkPolicySend(t, instance, http.MethodDelete, url, "", owner.Token())
		assert.Equal(t, http.StatusNoContent, status, "%s", body)
	})

	for _, resource := range []struct{ path, id, member, policy string }{
		{"networks", shared, "network", "network"},
		{"networks", external, "network", "network"},
		{"subnets", sharedSubnet, "subnet", "subnet"},
		{"address-scopes", sharedScope, "address_scope", "address_scope"},
		{"subnetpools", sharedPool, "subnetpool", "subnetpool"},
		{"qos/policies", sharedQoS, "policy", "policy"},
	} {
		t.Run("shared "+resource.path, func(t *testing.T) {
			url := root + resource.path + "/" + resource.id

			status, body := networkPolicySend(t, instance, http.MethodGet, url, "", stranger)
			assert.Equal(t, http.StatusOK, status, "%s", body)
			status, body = networkPolicySend(t, instance, http.MethodPut, url,
				policyRoleUpdate(resource.member), stranger)
			assert.Equal(t, http.StatusForbidden, status, "%s", body)
			assert.Contains(t, string(body), "rule:update_"+resource.policy)
			status, body = networkPolicySend(t, instance, http.MethodDelete, url, "", stranger)
			assert.Equal(t, http.StatusForbidden, status, "%s", body)
			assert.Contains(t, string(body), "rule:delete_"+resource.policy)
		})
	}
}

func policyRoleUpdate(member string) string {
	switch member {
	case "address_scope":
		return `{"address_scope":{"name":"x"}}`
	case "rbac_policy":
		return `{"rbac_policy":{"target_tenant":"*"}}`
	}
	return `{"` + member + `":{"description":"x"}}`
}

func createPolicyProject(t *testing.T, instance *httptest.Server, admin, name string) string {
	t.Helper()
	status, data := keystoneRequest(t, instance, admin, http.MethodPost, "/projects",
		`{"project":{"name":"`+name+`"}}`)
	require.Equal(t, http.StatusCreated, status, "%s", data)
	var created struct {
		Project struct {
			ID string `json:"id"`
		} `json:"project"`
	}
	require.NoError(t, json.Unmarshal(data, &created))
	return created.Project.ID
}
