package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/services/revisions/revision_plugin.py#L222-L272
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/api/v2/resource.py#L93-L101
func TestNeutronRevisionMatchRefusesUnversionedWritesWire(t *testing.T) {
	instance := startServer(t, "")
	issued := issueAdminToken(t, instance, "")
	send := func(method, path, body, match string) (int, []byte) {
		headers := map[string]string{"X-Auth-Token": issued.ID}
		if match != "" {
			headers["If-Match"] = match
		}
		status, _, data := request(t, instance, method, networkPath+"/v2.0/"+path, body, headers)
		return status, data
	}
	create := func(path, body string) string {
		status, data := send(http.MethodPost, path, body, "")
		require.Equal(t, http.StatusCreated, status, "%s", data)
		var response map[string]map[string]any
		require.NoError(t, json.Unmarshal(data, &response))
		for _, resource := range response {
			return resource["id"].(string)
		}
		return ""
	}
	read := func(path string) string {
		status, data := send(http.MethodGet, path, "", "")
		require.Equal(t, http.StatusOK, status, "%s", data)
		return string(data)
	}
	refused := func(method, path, subject, body, collection string) {
		before := read(subject)

		status, data := send(method, path, body, "revision_number=1")

		require.Equal(t, http.StatusBadRequest, status, "%s %s: %s", method, path, data)
		assert.JSONEq(t, neutronError("BadRequest", fmt.Sprintf(
			"Bad %s request: Revision matching not supported for this resource.", collection)), string(data))
		assert.JSONEq(t, before, read(subject))
	}
	crashed := func(method, path, body string) {
		status, data := send(method, path, body, "revision_number=1")

		require.Equal(t, http.StatusInternalServerError, status, "%s %s: %s", method, path, data)
		assert.JSONEq(t, neutronError("HTTPInternalServerError",
			"Request Failed: internal server error while processing your request."), string(data))
	}
	accepted := func(method, path, body string, want int) {
		status, data := send(method, path, body, "revision_number=99")

		require.Equal(t, want, status, "%s %s: %s", method, path, data)
	}

	network := create("networks", `{"network":{"name":"guarded"}}`)
	scope := create("address-scopes", `{"address_scope":{"name":"guarded","ip_version":4}}`)
	policy := create("qos/policies", `{"policy":{"name":"guarded"}}`)
	rules := "qos/policies/" + policy + "/bandwidth_limit_rules"
	rule := create(rules, `{"bandwidth_limit_rule":{"max_kbps":100}}`)
	rbac := create("rbac-policies", fmt.Sprintf(
		`{"rbac_policy":{"object_type":"network","object_id":%q,"action":"access_as_shared",`+
			`"target_tenant":"11111111111111111111111111111111"}}`, network))

	scopePath := "address-scopes/" + scope
	refused(http.MethodPut, scopePath, scopePath, `{"address_scope":{"name":"guarded"}}`, "address_scopes")
	accepted(http.MethodPut, scopePath, `{"address_scope":{}}`, http.StatusOK)
	refused(http.MethodDelete, scopePath, scopePath, "", "address_scopes")

	crashed(http.MethodPost, "qos/policies/"+policy+"/dscp_marking_rules", `{"dscp_marking_rule":{"dscp_mark":10}}`)
	crashed(http.MethodGet, rules, "")
	accepted(http.MethodGet, rules+"/"+rule, "", http.StatusOK)
	refused(http.MethodPut, rules+"/"+rule, rules+"/"+rule,
		`{"bandwidth_limit_rule":{"max_kbps":200}}`, "bandwidth_limit_rules")
	accepted(http.MethodPut, rules+"/"+rule, `{"bandwidth_limit_rule":{}}`, http.StatusOK)
	refused(http.MethodDelete, rules+"/"+rule, rules+"/"+rule, "", "bandwidth_limit_rules")

	rbacPath := "rbac-policies/" + rbac
	refused(http.MethodPut, rbacPath, rbacPath, `{"rbac_policy":{"target_tenant":"22222222222222222222222222222222"}}`, "rbac_policies")
	refused(http.MethodPut, rbacPath, rbacPath, `{"rbac_policy":{"target_tenant":"11111111111111111111111111111111"}}`, "rbac_policies")
	refused(http.MethodDelete, rbacPath, rbacPath, "", "rbac_policies")

	tags := "networks/" + network + "/tags"
	status, data := send(http.MethodPut, tags, `{"tags":["red"]}`, "")
	require.Equal(t, http.StatusOK, status, "%s", data)
	before := read(tags)
	for _, request := range []struct{ method, path, body string }{
		{http.MethodGet, tags, ""},
		{http.MethodGet, tags + "/red", ""},
		{http.MethodPost, tags, `{"tags":["blue"]}`},
		{http.MethodPut, tags, `{"tags":["red"]}`},
		{http.MethodPut, tags + "/blue", ""},
		{http.MethodDelete, tags + "/red", ""},
		{http.MethodDelete, tags + "/missing", ""},
		{http.MethodDelete, tags, ""},
	} {
		crashed(request.method, request.path, request.body)
	}
	assert.JSONEq(t, before, read(tags))

	external := create("floatingips", fmt.Sprintf(
		`{"floatingip":{"floating_network_id":%q}}`, externalNetworkID))
	subnet := create("subnets", fmt.Sprintf(
		`{"subnet":{"network_id":%q,"ip_version":4,"cidr":"192.0.2.0/24"}}`, network))
	router := create("routers", fmt.Sprintf(
		`{"router":{"external_gateway_info":{"network_id":%q}}}`, externalNetworkID))
	status, data = send(http.MethodPut, "routers/"+router+"/add_router_interface",
		fmt.Sprintf(`{"subnet_id":%q}`, subnet), "")
	require.Equal(t, http.StatusOK, status, "%s", data)
	port := create("ports", fmt.Sprintf(`{"port":{"network_id":%q}}`, network))
	forwardings := "floatingips/" + external + "/port_forwardings"
	var created struct {
		Port struct {
			FixedIPs []struct {
				Address string `json:"ip_address"`
			} `json:"fixed_ips"`
		} `json:"port"`
	}
	require.NoError(t, json.Unmarshal([]byte(read("ports/"+port)), &created))
	require.NotEmpty(t, created.Port.FixedIPs)
	body := fmt.Sprintf(`{"port_forwarding":{"internal_port_id":%q,"internal_ip_address":%q,`+
		`"internal_port":80,"external_port":8080,"protocol":"tcp"}}`, port, created.Port.FixedIPs[0].Address)

	crashed(http.MethodPost, forwardings, body)
	crashed(http.MethodGet, forwardings, "")
	forwarding := forwardings + "/" + create(forwardings, body)
	refused(http.MethodPut, forwarding, forwarding,
		`{"port_forwarding":{"external_port":8081}}`, "port_forwardings")
	refused(http.MethodDelete, forwarding, forwarding, "", "port_forwardings")
}

func TestNeutronRevisionHeaderOutsideResourceWritesWire(t *testing.T) {
	instance := startServer(t, "")
	issued := issueAdminToken(t, instance, "")
	network := createPolicyNetworkResource(t, instance, networksPath, `{"network":{"name":"kept"}}`, issued.ID)
	const failure = "Request Failed: internal server error while processing your request."
	quota := networkPath + "/v2.0/quotas/" + issued.Project.ID
	malformed := neutronError("BadRequest",
		"Bad if-match request: Revision number etag must be in the format of revision_number=<int>.")
	crashed := neutronError("HTTPInternalServerError", failure)

	for _, test := range []struct {
		method, path, body, match string
		status                    int
		response                  string
	}{
		{http.MethodGet, networksPath, "", "revision_number=x", http.StatusBadRequest, malformed},
		{http.MethodGet, networksPath + "/" + network, "", "revision_number=x", http.StatusBadRequest, malformed},
		{http.MethodPost, networksPath, `{"network":{}}`, "revision_number=x", http.StatusBadRequest, malformed},
		{http.MethodGet, networksPath, "", "revision_number=1", http.StatusInternalServerError, crashed},
		{http.MethodPost, networksPath, `{"network":{}}`, "revision_number=1", http.StatusInternalServerError, crashed},
		{http.MethodGet, quota, "", "revision_number=1", http.StatusInternalServerError, crashed},
		{http.MethodPut, quota, `{"quota":{"network":5}}`, "revision_number=1", http.StatusInternalServerError, crashed},
		{http.MethodDelete, quota, "", "revision_number=1", http.StatusInternalServerError, crashed},
		{http.MethodGet, networksPath + "/" + network, "", "revision_number=99", http.StatusOK, ""},
		{http.MethodGet, networkPath + "/v2.0/extensions", "", "revision_number=x", http.StatusOK, ""},
	} {
		status, _, data := request(t, instance, test.method, test.path, test.body,
			map[string]string{"X-Auth-Token": issued.ID, "If-Match": test.match})

		require.Equal(t, test.status, status, "%s %s: %s", test.method, test.path, data)
		if test.response != "" {
			assert.JSONEq(t, test.response, string(data), "%s %s", test.method, test.path)
		}
	}
}
