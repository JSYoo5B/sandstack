package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/flavors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/validation/__init__.py#L383-L452
func TestNovaClosedQuerySchemasWire(t *testing.T) {
	instance := startServer(t, "")
	token, projectID := primaryComputeToken(t, instance)
	admin := computeRoleToken(t, instance, projectID, "admin")
	server := "/servers/" + fixtureServerID

	for _, route := range []string{
		server, server + "/ips", server + "/ips/private", server + "/metadata", server + "/metadata/key",
		server + "/topology", server + "/os-interface", server + "/os-interface/missing",
		server + "/os-security-groups", server + "/os-server-password", server + "/diagnostics",
		server + "/migrations", server + "/migrations/1", server + "/os-instance-actions/missing",
		"/flavors/1", "/flavors/missing", "/flavors/1/os-extra_specs", "/flavors/1/os-extra_specs/key",
		"/flavors/1/os-flavor-access", "/os-aggregates", "/os-aggregates/1", "/os-availability-zone",
		"/os-availability-zone/detail", "/extensions", "/extensions/os-keypairs", "/os-instance_usage_audit_log",
		"/os-instance_usage_audit_log/2026-01-01", "/os-server-groups/missing", "/os-quota-class-sets/default",
	} {
		status, headers, body := computeVersionCall(t, instance, token, "2.102", http.MethodGet, route+"?bogus=1", "")
		requireNovaMessage(t, http.StatusBadRequest, "badRequest",
			"Additional properties are not allowed ('bogus' was unexpected)", status, headers, body)

		status, _, body = computeVersionCall(t, instance, token, "2.101", http.MethodGet, route+"?bogus=1", "")
		assert.NotEqual(t, http.StatusBadRequest, status, "%s: %s", route, body)
	}
	for _, route := range []string{
		server + "/tags", "/os-quota-sets/" + projectID + "/defaults",
	} {
		status, _, body := computeVersionCall(t, instance, admin, "2.102", http.MethodGet, route+"?bogus=1", "")
		assert.Equal(t, http.StatusOK, status, "%s: %s", route, body)
	}
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/views/flavors.py#L68-L75
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/flavors.py#L76-L145
func TestNovaFlavorCleanupWire(t *testing.T) {
	instance := startServer(t, "")
	_, projectID := primaryComputeToken(t, instance)
	admin := computeRoleToken(t, instance, projectID, "admin")
	call := func(version, method, path, body string) (int, []byte) {
		status, _, response := computeVersionCall(t, instance, admin, version, method, path, body)
		return status, response
	}
	requireTrimmed := func(body []byte) {
		t.Helper()
		assert.NotContains(t, string(body), "rxtx_factor")
		assert.NotContains(t, string(body), "OS-FLV-DISABLED:disabled")
		assert.Contains(t, string(body), `"swap":0`)
	}
	flavor := `{"flavor":{"name":"custom.large","id":"custom","ram":64,"vcpus":1,"disk":0`
	names := func(query string) []string {
		status, body := call("2.102", http.MethodGet, "/flavors?"+query, "")
		require.Equal(t, http.StatusOK, status, "%s", body)
		var listed struct {
			Flavors []struct{ Name string }
		}
		require.NoError(t, json.Unmarshal(body, &listed))
		result := []string{}
		for _, item := range listed.Flavors {
			result = append(result, item.Name)
		}
		return result
	}

	refusedStatus, refused := call("2.102", http.MethodPost, "/flavors", flavor+`,"rxtx_factor":2}}`)
	createStatus, created := call("2.102", http.MethodPost, "/flavors", flavor+`}}`)
	updateStatus, updated := call("2.102", http.MethodPut, "/flavors/custom", `{"flavor":{"description":"d"}}`)
	showStatus, shown := call("2.102", http.MethodGet, "/flavors/custom", "")
	detailStatus, detailed := call("2.102", http.MethodGet, "/flavors/detail", "")
	_, older := call("2.101", http.MethodGet, "/flavors/custom", "")
	sortStatus, sorted := call("2.102", http.MethodGet, "/flavors?sort_key=rxtx_factor", "")
	olderSortStatus, _ := call("2.101", http.MethodGet, "/flavors?sort_key=rxtx_factor", "")
	olderNameStatus, olderName := call("2.101", http.MethodGet, "/flavors?name=large", "")
	_, paged := call("2.102", http.MethodGet, "/flavors?name=tiny&name=.&limit=1", "")

	require.Equal(t, http.StatusBadRequest, refusedStatus, "%s", refused)
	assert.Contains(t, string(refused), "'rxtx_factor' was unexpected")
	for _, result := range []struct {
		status int
		body   []byte
	}{{createStatus, created}, {updateStatus, updated}, {showStatus, shown}, {detailStatus, detailed}} {
		require.Equal(t, http.StatusOK, result.status, "%s", result.body)
		requireTrimmed(result.body)
	}
	assert.Contains(t, string(older), `"rxtx_factor":1.0`)
	assert.Contains(t, string(older), `"OS-FLV-DISABLED:disabled":false`)
	assert.Equal(t, http.StatusBadRequest, sortStatus, "%s", sorted)
	assert.Equal(t, http.StatusOK, olderSortStatus)
	assert.Equal(t, http.StatusBadRequest, olderNameStatus, "%s", olderName)
	assert.Equal(t, []string{"custom.large"}, names("name=m.lar"))
	assert.Empty(t, names("name=%5B"))
	assert.Contains(t, string(paged), "name=.")
}

// https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/compute/v2/flavors/results.go#L40-L126
func TestGophercloudReadsFlavorWithoutRxTxFactor(t *testing.T) {
	instance := startServer(t, "")
	compute := newBootClients(t, instance).compute
	compute.Microversion = "2.102"

	flavor, err := flavors.Get(t.Context(), compute, "1").Extract()

	require.NoError(t, err)
	assert.Equal(t, "m1.tiny", flavor.Name)
	assert.Zero(t, flavor.RxTxFactor)
}
