package server_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/pecan_wsgi/controllers/utils.py#L229-L259
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/db_base_plugin_v2.py#L454-L469
func TestNeutronBulkCreatesOtherCollectionsAllOrNothingWire(t *testing.T) {
	const base = "/network/v2.0/"
	const missing = "00000000-0000-4000-8000-000000000000"

	wire := newNeutronWire(t)
	list := func(path string) []any {
		status, body := wire.call(http.MethodGet, path, "")
		require.Equal(t, http.StatusOK, status, "%s", body)
		var response map[string][]any
		require.NoError(t, json.Unmarshal(body, &response))
		for _, items := range response {
			return items
		}
		return nil
	}
	external := list(networksPath + "?router:external=true")[0].(map[string]any)["id"].(string)
	network := wire.createNetwork("trunked")["id"].(string)
	port := func() string {
		return wire.object(http.MethodPost, portsPath, `{"port":{"network_id":"`+network+`"}}`,
			http.StatusCreated, "port")["id"].(string)
	}
	parent, other := port(), port()
	gateway := `{"external_gateway_info":{"network_id":"` + external + `"}}`
	floating := `{"floating_network_id":"` + external + `"}`
	trunk := func(id string) string { return `{"port_id":"` + id + `"}` }

	cases := []struct {
		collection, path, first, second, failing string
		status                                   int
	}{
		{"routers", "routers", gateway, `{"name":"plain"}`,
			`{"external_gateway_info":{"network_id":"` + missing + `"}}`, http.StatusNotFound},
		{"floatingips", "floatingips", floating, floating,
			`{"floating_network_id":"` + external + `","port_id":"` + missing + `"}`, http.StatusNotFound},
		{"security_groups", "security-groups", `{"name":"a"}`, `{"name":"b"}`,
			`{"name":"default"}`, http.StatusConflict},
		{"address_groups", "address-groups", `{"name":"a","addresses":["192.0.2.1/32"]}`,
			`{"name":"b","addresses":[]}`, `{"bogus":1}`, http.StatusBadRequest},
		{"address_scopes", "address-scopes", `{"name":"a","ip_version":4}`,
			`{"name":"b","ip_version":6}`, `{"name":"c"}`, http.StatusBadRequest},
		{"subnetpools", "subnetpools", `{"name":"a","prefixes":["10.0.0.0/16"]}`,
			`{"name":"b","prefixes":["10.1.0.0/16"]}`,
			`{"name":"c","prefixes":["10.2.0.0/16"],"address_scope_id":"` + missing + `"}`, http.StatusNotFound},
		{"trunks", "trunks", trunk(parent), trunk(other), trunk(parent), http.StatusConflict},
	}
	for _, item := range cases {
		t.Run(item.collection, func(t *testing.T) {
			path := base + item.path
			body := func(items ...string) string {
				return `{"` + item.collection + `":[` + strings.Join(items, ",") + `]}`
			}
			before := list(path)
			ports := list(portsPath)

			failedStatus, failed := wire.call(http.MethodPost, path, body(item.first, item.failing))

			assert.Equal(t, item.status, failedStatus, "%s", failed)
			assert.ElementsMatch(t, before, list(path))
			assert.ElementsMatch(t, ports, list(portsPath))

			createdStatus, created := wire.call(http.MethodPost, path, body(item.first, item.second))

			require.Equal(t, http.StatusCreated, createdStatus, "%s", created)
			var response map[string][]any
			require.NoError(t, json.Unmarshal(created, &response))
			assert.Len(t, response[item.collection], 2)
		})
	}
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/pecan_wsgi/hooks/quota_enforcement.py#L35-L76
func TestNeutronBulkCreateChecksQuotaForTheWholeRequestWire(t *testing.T) {
	wire := newNeutronWire(t)

	status, body := wire.call(http.MethodPost, "/network/v2.0/routers",
		`{"routers":[`+strings.Repeat(`{},`, 10)+`{}]}`)
	_, routers := wire.call(http.MethodGet, "/network/v2.0/routers", "")

	assert.Equal(t, http.StatusConflict, status)
	assert.JSONEq(t, neutronError("OverQuota", "Quota exceeded for resources: ['router']."), string(body))
	assert.JSONEq(t, `{"routers":[]}`, string(routers))
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/api/v2/base.py#L712-L760
func TestNeutronRefusesBulkCreateForIrregularPluralsWire(t *testing.T) {
	wire := newNeutronWire(t)

	rbacStatus, rbac := wire.call(http.MethodPost, "/network/v2.0/rbac-policies", `{"rbac_policies":[{}]}`)
	qosStatus, qos := wire.call(http.MethodPost, "/network/v2.0/qos/policies", `{"policies":[{"name":"a"}]}`)

	assert.Equal(t, http.StatusBadRequest, rbacStatus)
	assert.JSONEq(t, neutronError("HTTPBadRequest", "Unable to find 'rbac_policy' in request body"), string(rbac))
	assert.Equal(t, http.StatusBadRequest, qosStatus)
	assert.JSONEq(t, neutronError("HTTPBadRequest", "Unable to find 'policy' in request body"), string(qos))
}
