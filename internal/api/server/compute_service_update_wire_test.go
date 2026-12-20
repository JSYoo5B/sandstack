package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const computeServiceUUID = "8a4b6c2d-9e1f-4a3b-b5c7-d8e9f0a1b2c3"

type computeServiceFixture struct {
	instance *httptest.Server
	admin    string
	member   string
}

func newComputeServiceFixture(t *testing.T) computeServiceFixture {
	t.Helper()
	instance := startServer(t, "")
	member, projectID := primaryComputeToken(t, instance)
	return computeServiceFixture{
		instance: instance, admin: computeRoleToken(t, instance, projectID, "admin"), member: member,
	}
}

func (f computeServiceFixture) call(t *testing.T, token, version, method, path, body string) (int, []byte) {
	t.Helper()
	status, _, data := request(t, f.instance, method, computePath+path, body,
		map[string]string{"X-Auth-Token": token, "OpenStack-API-Version": "compute " + version})
	return status, data
}

func (f computeServiceFixture) computeService(t *testing.T, version string) map[string]any {
	t.Helper()
	status, body := f.call(t, f.admin, version, http.MethodGet, "/os-services?binary=nova-compute", "")
	require.Equal(t, http.StatusOK, status, "%s", body)
	var listed struct {
		Services []map[string]any `json:"services"`
	}
	require.NoError(t, json.Unmarshal(body, &listed))
	require.Len(t, listed.Services, 1)
	delete(listed.Services[0], "updated_at")
	return listed.Services[0]
}

func (f computeServiceFixture) hypervisor(t *testing.T) map[string]any {
	t.Helper()
	status, body := f.call(t, f.admin, "2.1", http.MethodGet, "/os-hypervisors/1", "")
	require.Equal(t, http.StatusOK, status, "%s", body)
	var shown struct {
		Hypervisor map[string]any `json:"hypervisor"`
	}
	require.NoError(t, json.Unmarshal(body, &shown))
	return shown.Hypervisor
}

func (f computeServiceFixture) statisticsCount(t *testing.T) float64 {
	t.Helper()
	status, body := f.call(t, f.admin, "2.1", http.MethodGet, "/os-hypervisors/statistics", "")
	require.Equal(t, http.StatusOK, status, "%s", body)
	var shown struct {
		Statistics map[string]float64 `json:"hypervisor_statistics"`
	}
	require.NoError(t, json.Unmarshal(body, &shown))
	return shown.Statistics["count"]
}

func (f computeServiceFixture) zones(t *testing.T) string {
	t.Helper()
	status, body := f.call(t, f.member, "2.1", http.MethodGet, "/os-availability-zone", "")
	require.Equal(t, http.StatusOK, status, "%s", body)
	return strings.TrimSpace(string(body))
}

func (f computeServiceFixture) createServer(t *testing.T, zone string) (int, map[string]any) {
	t.Helper()
	extra := ""
	if zone != "" {
		extra = fmt.Sprintf(`,"availability_zone":%q`, zone)
	}
	status, body := f.call(t, f.member, "2.37", http.MethodPost, "/servers",
		`{"server":{"name":"scheduled","imageRef":"`+fixtureImageID+`","flavorRef":"1","networks":"none"`+extra+`}}`)
	if status != http.StatusAccepted {
		var fault map[string]any
		require.NoError(t, json.Unmarshal(body, &fault))
		return status, fault
	}
	var created struct {
		Server struct {
			ID string `json:"id"`
		} `json:"server"`
	}
	require.NoError(t, json.Unmarshal(body, &created))
	status, body = f.call(t, f.member, "2.1", http.MethodGet, "/servers/"+created.Server.ID, "")
	require.Equal(t, http.StatusOK, status, "%s", body)
	var shown struct {
		Server map[string]any `json:"server"`
	}
	require.NoError(t, json.Unmarshal(body, &shown))
	return http.StatusAccepted, shown.Server
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/services.py#L133-L221
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/availability_zones.py#L108-L158
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/scheduler/manager.py#L277-L283
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/db/main/api.py#L936-L951
func TestNovaComputeServiceDisableStopsScheduling(t *testing.T) {
	f := newComputeServiceFixture(t)
	body := `{"host":"sandstack","binary":"nova-compute","disabled_reason":"maintenance"}`

	status, disabled := f.call(t, f.admin, "2.1", http.MethodPut, "/os-services/disable-log-reason", body)

	require.Equal(t, http.StatusOK, status, "%s", disabled)
	assert.Equal(t, `{"service":{"host":"sandstack","binary":"nova-compute","status":"disabled",`+
		`"disabled_reason":"maintenance"}}`, strings.TrimSpace(string(disabled)))
	assert.Equal(t, map[string]any{
		"binary": "nova-compute", "host": "sandstack", "id": 1.0, "zone": "nova", "status": "disabled",
		"state": "up", "disabled_reason": "maintenance",
	}, f.computeService(t, "2.1"))
	hypervisor := f.hypervisor(t)
	assert.Equal(t, "disabled", hypervisor["status"])
	assert.Equal(t, "up", hypervisor["state"])
	assert.Equal(t, "maintenance", hypervisor["service"].(map[string]any)["disabled_reason"])
	assert.Equal(t, 0.0, f.statisticsCount(t))
	assert.Equal(t, `{"availabilityZoneInfo":[{"zoneName":"nova","zoneState":{"available":false},"hosts":null}]}`,
		f.zones(t))
	zoneStatus, zoneFault := f.createServer(t, "nova")
	assert.Equal(t, http.StatusBadRequest, zoneStatus)
	assert.Equal(t, map[string]any{"badRequest": map[string]any{
		"code": 400.0, "message": "The requested availability zone is not available",
	}}, zoneFault)
	_, server := f.createServer(t, "")
	assert.Equal(t, "ERROR", server["status"])
	assert.Equal(t, "No valid host was found. ", server["fault"].(map[string]any)["message"])

	status, plain := f.call(t, f.admin, "2.1", http.MethodPut, "/os-services/disable",
		`{"host":"sandstack","binary":"nova-compute","disabled_reason":"ignored"}`)
	require.Equal(t, http.StatusOK, status, "%s", plain)
	assert.Equal(t, `{"service":{"host":"sandstack","binary":"nova-compute","status":"disabled"}}`,
		strings.TrimSpace(string(plain)))
	assert.Nil(t, f.computeService(t, "2.1")["disabled_reason"])

	status, enabled := f.call(t, f.admin, "2.1", http.MethodPut, "/os-services/enable",
		`{"host":"sandstack","binary":"nova-compute"}`)
	require.Equal(t, http.StatusOK, status, "%s", enabled)
	assert.Equal(t, `{"service":{"host":"sandstack","binary":"nova-compute","status":"enabled"}}`,
		strings.TrimSpace(string(enabled)))
	assert.Equal(t, 1.0, f.statisticsCount(t))
	_, server = f.createServer(t, "nova")
	assert.Equal(t, "ACTIVE", server["status"], "%v", server["fault"])
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/services.py#L173-L191
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/scheduler/filters/compute_filter.py#L35-L48
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/servicegroup/api.py#L72-L79
func TestNovaComputeServiceForceDownStopsScheduling(t *testing.T) {
	f := newComputeServiceFixture(t)
	body := `{"host":"sandstack","binary":"nova-compute","forced_down":"yes"}`

	unknown, unknownBody := f.call(t, f.admin, "2.10", http.MethodPut, "/os-services/force-down",
		`{"host":"sandstack","binary":"nova-compute"}`)
	status, forced := f.call(t, f.admin, "2.11", http.MethodPut, "/os-services/force-down", body)

	assert.Equal(t, http.StatusNotFound, unknown)
	assert.JSONEq(t, `{"itemNotFound":{"code":404,"message":"Unknown action"}}`, string(unknownBody))
	require.Equal(t, http.StatusOK, status, "%s", forced)
	assert.Equal(t, `{"service":{"host":"sandstack","binary":"nova-compute","forced_down":true}}`,
		strings.TrimSpace(string(forced)))
	service := f.computeService(t, "2.11")
	assert.Equal(t, "down", service["state"])
	assert.Equal(t, "enabled", service["status"])
	assert.Equal(t, true, service["forced_down"])
	assert.Equal(t, "down", f.hypervisor(t)["state"])
	uptimeStatus, uptime := f.call(t, f.admin, "2.1", http.MethodGet, "/os-hypervisors/1/uptime", "")
	assert.Equal(t, http.StatusBadRequest, uptimeStatus)
	assert.JSONEq(t, `{"badRequest":{"code":400,"message":`+
		`"Compute service of sandstack is unavailable at this time."}}`, string(uptime))
	assert.Equal(t, 1.0, f.statisticsCount(t))
	assert.Contains(t, f.zones(t), `"available":true`)
	_, server := f.createServer(t, "")
	assert.Equal(t, "ERROR", server["status"])
	assert.Equal(t, "No valid host was found. There are not enough hosts available.",
		server["fault"].(map[string]any)["message"])
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/services.py#L133-L221
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/services.py#L19-L54
func TestNovaComputeServiceActionErrors(t *testing.T) {
	f := newComputeServiceFixture(t)
	tests := []struct {
		name, version, action, body string
		status                      int
		message                     string
	}{
		{"schema before policy", "2.1", "disable", `{"host":"sandstack"}`, http.StatusBadRequest,
			"'binary' is a required property"},
		{"forced_down before 2.11", "2.10", "force-down",
			`{"host":"sandstack","binary":"nova-compute","forced_down":true}`, http.StatusBadRequest,
			"Additional properties are not allowed ('forced_down' was unexpected)"},
		{"unknown action", "2.1", "pause", `{"host":"sandstack","binary":"nova-compute"}`,
			http.StatusNotFound, "Unknown action"},
		{"missing reason", "2.1", "disable-log-reason", `{"host":"sandstack","binary":"nova-scheduler"}`,
			http.StatusBadRequest, "Missing disabled reason field"},
		{"missing forced_down", "2.11", "force-down", `{"host":"sandstack","binary":"nova-compute"}`,
			http.StatusBadRequest, "Missing forced_down field"},
		{"other binary", "2.1", "disable", `{"host":"sandstack","binary":"nova-scheduler"}`,
			http.StatusBadRequest,
			"Updating a nova-scheduler service is not supported. Only nova-compute services can be updated."},
		{"unknown host", "2.1", "enable", `{"host":"other","binary":"nova-compute"}`,
			http.StatusNotFound, "Host 'other' is not mapped to any cell"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			status, body := f.call(t, f.admin, test.version, http.MethodPut, "/os-services/"+test.action, test.body)

			assert.Equal(t, test.status, status, "%s", body)
			assert.Contains(t, string(body), fmt.Sprintf(`"message":%q`, test.message))
		})
	}
	t.Run("policy", func(t *testing.T) {
		status, headers, body := request(t, f.instance, http.MethodPut, computePath+"/os-services/disable",
			`{"host":"sandstack","binary":"nova-compute"}`, map[string]string{"X-Auth-Token": f.member})

		requireNovaPolicyRefusal(t, "os_compute_api:os-services:update", status, headers, body)
	})
	assert.Equal(t, "enabled", f.computeService(t, "2.1")["status"])
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/services.py#L427-L504
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/services.py#L56-L68
func TestNovaComputeServiceUpdateByUUID(t *testing.T) {
	f := newComputeServiceFixture(t)
	tests := []struct {
		name, id, body string
		status         int
		message        string
	}{
		{"action path", "disable", `{"status":"disabled"}`, http.StatusBadRequest, "Invalid uuid disable"},
		{"unknown service", "00000000-0000-4000-8000-000000000000", `{"status":"disabled"}`,
			http.StatusNotFound, "Service 00000000-0000-4000-8000-000000000000 could not be found."},
		{"other binary", "1f0b9a3c-6c1e-4f43-9b1e-6a1c0b6f3a02", `{"status":"disabled"}`, http.StatusBadRequest,
			"Updating a nova-scheduler service is not supported. Only nova-compute services can be updated."},
		{"enabled with reason", computeServiceUUID, `{"status":"enabled","disabled_reason":"r"}`,
			http.StatusBadRequest, "Specifying 'disabled_reason' with status 'enabled' is invalid."},
		{"no updates", computeServiceUUID, `{"disabled_reason":"r"}`, http.StatusBadRequest,
			"No updates were requested. Fields 'status' or 'forced_down' should be specified."},
		{"host field", computeServiceUUID, `{"host":"sandstack"}`, http.StatusBadRequest,
			"Additional properties are not allowed ('host' was unexpected)"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			status, body := f.call(t, f.admin, "2.53", http.MethodPut, "/os-services/"+test.id, test.body)

			assert.Equal(t, test.status, status, "%s", body)
			assert.Contains(t, string(body), fmt.Sprintf(`"message":%q`, test.message))
		})
	}

	status, body := f.call(t, f.admin, "2.53", http.MethodPut, "/os-services/"+computeServiceUUID,
		`{"status":"disabled","disabled_reason":"maintenance","forced_down":true}`)

	require.Equal(t, http.StatusOK, status, "%s", body)
	var updated struct {
		Service map[string]any `json:"service"`
	}
	require.NoError(t, json.Unmarshal(body, &updated))
	assert.Regexp(t, novaServiceTimePattern, updated.Service["updated_at"])
	delete(updated.Service, "updated_at")
	want := map[string]any{
		"binary": "nova-compute", "host": "sandstack", "id": computeServiceUUID, "zone": "nova",
		"status": "disabled", "state": "down", "disabled_reason": "maintenance", "forced_down": true,
	}
	assert.Equal(t, want, updated.Service)
	assert.Equal(t, want, f.computeService(t, "2.53"))
	_, oldAction := f.call(t, f.admin, "2.11", http.MethodPut, "/os-services/"+computeServiceUUID,
		`{"host":"sandstack","binary":"nova-compute"}`)
	assert.Contains(t, string(oldAction), "Unknown action")
}
