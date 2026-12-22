package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/instance_usage_audit_log.py#L34-L130
func TestNovaInstanceUsageAuditLog(t *testing.T) {
	instance := startServer(t, "")
	_, projectID := primaryComputeToken(t, instance)
	admin := computeRoleToken(t, instance, projectID, "admin")
	const march = `"period_beginning":"2026-02-01 00:00:00","period_ending":"2026-03-01 00:00:00",` +
		`"num_hosts":1,"num_hosts_done":0,"num_hosts_running":0,"num_hosts_not_run":1,` +
		`"hosts_not_run":["sandstack"],"total_instances":0,"total_errors":0,` +
		`"overall_status":"0 of 1 hosts done. 0 errors.","log":{}`
	get := func(path string) (int, []byte) {
		t.Helper()
		status, _, body := computeCall(t, instance, admin, http.MethodGet, path, "")
		return status, body
	}

	for _, before := range []string{"2026-03-15%2012:00:00", "2026-3-1%201:2:3.5"} {
		status, body := get("/os-instance_usage_audit_log/" + before)

		require.Equal(t, http.StatusOK, status, "%s", body)
		assert.JSONEq(t, `{"instance_usage_audit_log":{`+march+`}}`, string(body), before)
	}
	for _, before := range []string{"2026-02-30%2000:00:00", "2026-03-01", "2026-03-01%2000:00:60", "now.1"} {
		status, body := get("/os-instance_usage_audit_log/" + before)

		require.Equal(t, http.StatusBadRequest, status, "%s", body)
		assert.Contains(t, string(body), "Invalid timestamp for date ", before)
	}
	status, body := get("/os-instance_usage_audit_log?unknown=1")

	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.Contains(t, string(body), `"instance_usage_audit_logs":{"period_beginning":"`)
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/policies/instance_usage_audit_log.py
func TestNovaInstanceUsageAuditLogRequiresAdmin(t *testing.T) {
	instance := startServer(t, "")
	member, _ := primaryComputeToken(t, instance)

	status, headers, body := computeCall(t, instance, member, http.MethodGet, "/os-instance_usage_audit_log", "")
	showStatus, showHeaders, showBody := computeCall(
		t, instance, member, http.MethodGet, "/os-instance_usage_audit_log/bad", "")

	requireNovaPolicyRefusal(t, "os_compute_api:os-instance-usage-audit-log:list", status, headers, body)
	requireNovaPolicyRefusal(t, "os_compute_api:os-instance-usage-audit-log:show",
		showStatus, showHeaders, showBody)
}
