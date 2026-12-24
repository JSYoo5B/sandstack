package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const bulkFailureMessage = "Request Failed: internal server error while processing your request."

// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/etc/neutron/api-paste.ini#L8-L11
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/api/v2/base.py#L723-L732
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/extensions/l3.py#L34-L41
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/extensions/segment.py#L31-L41
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/extensions/subnet_onboard.py#L29-L39
func TestNeutronRefusesBulkCreateWithoutAllowBulkWire(t *testing.T) {
	const missing = "00000000-0000-4000-8000-000000000000"
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	reader := imagePolicyToken(t, instance, tokenProjectID(t, authenticate(t, instance)), "reader")
	expected := neutronError("HTTPBadRequest", "Bulk operation not supported")

	for collection, valid := range map[string]string{
		"routers": `{}`, "floatingips": `{"floating_network_id":"` + missing + `"}`,
		"trunks": `{"port_id":"` + missing + `"}`, "agents": `{}`,
		"subnetpools": `{"name":"a","prefixes":["10.0.0.0/16"]}`,
		"segments":    `{"network_id":"` + missing + `","network_type":"geneve"}`,
		"flavors":     `{"service_type":"QOS"}`, "service_profiles": `{"metainfo":"m"}`,
	} {
		t.Run(collection, func(t *testing.T) {
			path := "/network/v2.0/" + collection
			member := collection[:len(collection)-1]
			_, before := networkPolicySend(t, instance, http.MethodGet, path, "", admin)

			for _, request := range []struct{ method, path, body, token string }{
				{http.MethodPost, path, `{"` + collection + `":[` + valid + `]}`, admin},
				{http.MethodPost, path, `{"` + collection + `":[]}`, admin},
				{http.MethodPost, path, `{"` + collection + `":[],"` + member + `":` + valid + `}`, admin},
				{http.MethodPost, path, `{"` + collection + `":[{"bogus":1}]}`, reader},
				{http.MethodPut, path + "/" + missing, `{"` + collection + `":[]}`, admin},
			} {
				status, body := networkPolicySend(t, instance, request.method, request.path, request.body, request.token)

				assert.Equal(t, http.StatusBadRequest, status, "%s %s", request.method, request.body)
				assert.JSONEq(t, expected, string(body), "%s %s", request.method, request.body)
			}
			_, after := networkPolicySend(t, instance, http.MethodGet, path, "", admin)
			assert.JSONEq(t, string(before), string(after))
		})
	}
}

// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/api/v2/base.py#L514-L545
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/plugins/ml2/plugin.py#L212-L215
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/extensions/address_group.py#L28-L41
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/extensions/address_scope.py#L30-L40
func TestNeutronBulkCreateWithoutPluginMethodWire(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	token := provider.Token()
	reader := imagePolicyToken(t, instance, tokenProjectID(t, provider), "reader")

	for _, test := range []struct{ path, collection, action, item, invalid string }{
		{"address-groups", "address_groups", "create_address_group", `{"name":"a"}`, `{"bogus":1}`},
		{"address-scopes", "address_scopes", "create_address_scope", `{"name":"a","ip_version":4}`, `{"name":"a"}`},
	} {
		t.Run(test.collection, func(t *testing.T) {
			path := "/network/v2.0/" + test.path
			post := func(items, token string) (int, []byte) {
				return networkPolicySend(t, instance, http.MethodPost, path, `{"`+test.collection+`":[`+items+`]}`, token)
			}

			validStatus, valid := post(test.item, token)
			invalidStatus, _ := post(test.item+","+test.invalid, reader)
			readerStatus, refused := post(test.item, reader)
			emptyStatus, empty := post("", token)
			_, listed := networkPolicySend(t, instance, http.MethodGet, path, "", token)

			assert.Equal(t, http.StatusInternalServerError, validStatus)
			assert.JSONEq(t, neutronError("HTTPInternalServerError", bulkFailureMessage), string(valid))
			assert.Equal(t, http.StatusBadRequest, invalidStatus)
			assert.Equal(t, http.StatusForbidden, readerStatus)
			assert.JSONEq(t, neutronPolicyRefusal("rule:"+test.action), string(refused))
			assert.Equal(t, http.StatusBadRequest, emptyStatus)
			assert.JSONEq(t, neutronError("HTTPBadRequest", "Resources required"), string(empty))
			assert.JSONEq(t, `{"`+test.collection+`":[]}`, string(listed))
		})
	}
}

// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/db/securitygroups_db.py#L69-L73
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/api/v2/base.py#L473-L512
func TestNeutronBulkCreatesSecurityGroupsAllOrNothingWire(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	token := provider.Token()
	reader := imagePolicyToken(t, instance, tokenProjectID(t, provider), "reader")
	post := func(items, token string) (int, []byte) {
		return networkPolicySend(t, instance, http.MethodPost, securityGroupsPath, `{"security_groups":[`+items+`]}`, token)
	}
	names := func() []byte {
		_, body := networkPolicySend(t, instance, http.MethodGet, securityGroupsPath+"?fields=name&sort_key=name&sort_dir=asc", "", token)
		return body
	}
	tooMany := `{"name":"x"}`
	for range 10 {
		tooMany += `,{"name":"x"}`
	}

	conflictStatus, conflict := post(`{"name":"a"},{"name":"default"}`, token)
	quotaStatus, quota := post(tooMany, token)
	readerStatus, _ := post(tooMany, reader)
	unchanged := names()
	createdStatus, created := post(`{"name":"a"},{"security_group":{"name":"b"}}`, token)

	assert.Equal(t, http.StatusConflict, conflictStatus, "%s", conflict)
	assert.Equal(t, http.StatusConflict, quotaStatus)
	assert.JSONEq(t, neutronError("OverQuota", "Quota exceeded for resources: ['security_group']."), string(quota))
	assert.Equal(t, http.StatusForbidden, readerStatus)
	assert.JSONEq(t, `{"security_groups":[{"name":"default"}]}`, string(unchanged))
	require.Equal(t, http.StatusCreated, createdStatus, "%s", created)
	assert.JSONEq(t, `{"security_groups":[{"name":"a"},{"name":"b"},{"name":"default"}]}`, string(names()))
}

// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/api/v2/base.py#L723-L758
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/api/v2/base.py#L465-L475
func TestNeutronBulkCreateForIrregularPluralsWire(t *testing.T) {
	const missing = "00000000-0000-4000-8000-000000000000"
	wire := newNeutronWire(t)

	for _, test := range []struct{ path, collection, resource, item string }{
		{"rbac-policies", "rbac_policies", "rbac_policy",
			`{"object_type":"network","object_id":"` + missing + `","target_tenant":"*","action":"access_as_shared"}`},
		{"qos/policies", "policies", "policy", `{"name":"a"}`},
	} {
		t.Run(test.resource, func(t *testing.T) {
			path := "/network/v2.0/" + test.path

			pluralStatus, plural := wire.call(http.MethodPost, path, `{"`+test.collection+`":[`+test.item+`]}`)
			suffixStatus, suffixed := wire.call(http.MethodPost, path, `{"`+test.resource+`s":[`+test.item+`]}`)
			invalidStatus, _ := wire.call(http.MethodPost, path, `{"`+test.resource+`s":[{"bogus":1}]}`)
			emptyStatus, empty := wire.call(http.MethodPost, path, `{"`+test.resource+`s":[]}`)
			_, listed := wire.call(http.MethodGet, path, "")

			assert.Equal(t, http.StatusBadRequest, pluralStatus)
			assert.JSONEq(t, neutronError("HTTPBadRequest", "Unable to find '"+test.resource+"' in request body"), string(plural))
			assert.Equal(t, http.StatusInternalServerError, suffixStatus)
			assert.JSONEq(t, neutronError("HTTPInternalServerError", bulkFailureMessage), string(suffixed))
			assert.Equal(t, http.StatusBadRequest, invalidStatus)
			assert.Equal(t, http.StatusBadRequest, emptyStatus)
			assert.JSONEq(t, neutronError("HTTPBadRequest", "Resources required"), string(empty))
			assert.JSONEq(t, `{"`+test.collection+`":[]}`, string(listed))
		})
	}
}

// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/extensions/qos.py#L42-L76
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/api/v2/base.py#L402-L436
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/objects/qos/rule.py#L61-L92
func TestNeutronBulkCreatesQoSRulesWire(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	token := issueAdminToken(t, instance, "").ID
	reader := imagePolicyToken(t, instance, tokenProjectID(t, provider), "reader")
	policy := createPolicyNetworkResource(t, instance, "/network/v2.0/qos/policies", `{"policy":{"name":"a"}}`, token)
	path := "/network/v2.0/qos/policies/" + policy + "/bandwidth_limit_rules"
	post := func(items, token string) (int, []byte) {
		return networkPolicySend(t, instance, http.MethodPost, path, `{"bandwidth_limit_rules":[`+items+`]}`, token)
	}
	list := func() []byte {
		_, body := networkPolicySend(t, instance, http.MethodGet, path+"?fields=max_kbps&fields=direction", "", token)
		return body
	}
	egress, ingress := `{"max_kbps":1}`, `{"bandwidth_limit_rule":{"max_kbps":2,"direction":"ingress"}}`

	conflictStatus, conflict := post(egress+`,`+ingress+`,`+egress, token)
	invalidStatus, _ := post(egress+`,{}`, token)
	emptyStatus, _ := post("", token)
	readerStatus, _ := post(egress, reader)
	undone := list()
	createdStatus, created := post(egress+`,`+ingress, token)

	assert.Equal(t, http.StatusConflict, conflictStatus)
	assert.Contains(t, string(conflict), `"type":"QoSRulesConflict"`)
	assert.Equal(t, http.StatusBadRequest, invalidStatus)
	assert.Equal(t, http.StatusBadRequest, emptyStatus)
	assert.Equal(t, http.StatusForbidden, readerStatus)
	assert.JSONEq(t, `{"bandwidth_limit_rules":[]}`, string(undone))
	require.Equal(t, http.StatusCreated, createdStatus, "%s", created)
	var response struct {
		Rules []map[string]any `json:"bandwidth_limit_rules"`
	}
	require.NoError(t, json.Unmarshal(created, &response))
	require.Len(t, response.Rules, 2)
	for i, direction := range []string{"egress", "ingress"} {
		assert.NotEmpty(t, response.Rules[i]["id"])
		delete(response.Rules[i], "id")
		assert.Equal(t, map[string]any{
			"max_kbps": float64(i + 1), "max_burst_kbps": float64(0), "direction": direction,
			"qos_policy_id": policy, "type": "bandwidth_limit",
		}, response.Rules[i])
	}
	listed := list()
	assert.Contains(t, string(listed), `"egress"`)
	assert.Contains(t, string(listed), `"ingress"`)
}
