package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
)

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/pecan_wsgi/hooks/quota_enforcement.py
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/securitygroups_db.py
func TestPortCreateQuotaOrderWire(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	const project = "quota-order-project"
	send := func(method, path, body string) (int, []byte) {
		t.Helper()
		return networkPolicySend(t, instance, method, path, body, admin)
	}
	networkID := createPolicyNetworkResource(t, instance, "/network/v2.0/networks",
		`{"network":{"shared":true}}`, admin)
	port := `{"network_id":"` + networkID + `","project_id":"` + project + `"}`
	quota := func(body string) {
		t.Helper()
		status, response := send(http.MethodPut, "/network/v2.0/quotas/"+project, `{"quota":`+body+`}`)
		assert.Equal(t, http.StatusOK, status, "%s", response)
	}

	quota(`{"port":0,"security_group_rule":0}`)
	bothStatus, both := send(http.MethodPost, "/network/v2.0/ports", `{"port":`+port+`}`)
	quota(`{"port":1}`)
	bulkStatus, bulk := send(http.MethodPost, "/network/v2.0/ports", `{"ports":[`+port+`,`+port+`]}`)
	rulesStatus, rules := send(http.MethodPost, "/network/v2.0/ports", `{"port":`+port+`}`)
	_, details := send(http.MethodGet, "/network/v2.0/quotas/"+project+"/details.json", "")

	assert.Equal(t, http.StatusConflict, bothStatus)
	assert.JSONEq(t, neutronError("OverQuota", "Quota exceeded for resources: ['port']."), string(both))
	assert.Equal(t, http.StatusConflict, bulkStatus)
	assert.JSONEq(t, neutronError("OverQuota", "Quota exceeded for resources: ['port']."), string(bulk))
	assert.Equal(t, http.StatusConflict, rulesStatus)
	assert.JSONEq(t, neutronError("OverQuota",
		"Quota exceeded for resources: ['security_group_rule']."), string(rules))
	assert.Contains(t, string(details), `"port":{"limit":1,"used":0,"reserved":0}`)
	assert.Contains(t, string(details), `"security_group":{"limit":10,"used":0,"reserved":0}`)
}
