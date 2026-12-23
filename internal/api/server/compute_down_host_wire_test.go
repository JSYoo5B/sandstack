package server_test

import (
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L215-L245
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L4256-L4282
func TestComputeServiceStateRefusesAndFailsMovesWire(t *testing.T) {
	instance := startServer(t, "")
	member, _ := primaryComputeToken(t, instance)
	admin := issueAdminToken(t, instance, "").ID
	server := "/servers/" + fixtureServerID
	update := func(action, body string) {
		t.Helper()
		status, _, response := computeVersionCall(t, instance, admin, "2.11", http.MethodPut, "/os-services/"+action,
			`{"host":"sandstack","binary":"nova-compute"`+body+`}`)
		require.Equal(t, http.StatusOK, status, "%s", response)
	}
	act := func(body string, code int) string {
		t.Helper()
		status, _, response := computeCall(t, instance, member, http.MethodPost, server+"/action", body)
		require.Equal(t, code, status, "%s", response)
		return string(response)
	}
	show := func() string {
		t.Helper()
		status, _, body := computeCall(t, instance, member, http.MethodGet, server, "")
		require.Equal(t, http.StatusOK, status, "%s", body)
		return string(body)
	}

	update("disable", "")
	act(`{"resize":{"flavorRef":"2"}}`, http.StatusAccepted)
	assert.Contains(t, show(), `"status":"ACTIVE"`)
	status, _, body := computeVersionCall(t, instance, admin, "2.59", http.MethodGet, "/os-migrations", "")
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.Contains(t, string(body), `"status":"error"`)
	act(`{"shelve":null}`, http.StatusAccepted)
	act(`{"unshelve":null}`, http.StatusAccepted)
	assert.Contains(t, show(), `"status":"SHELVED_OFFLOADED"`)

	update("enable", "")
	act(`{"unshelve":null}`, http.StatusAccepted)
	act(`{"resize":{"flavorRef":"2"}}`, http.StatusAccepted)
	update("force-down", `,"forced_down":true`)
	assert.Contains(t, act(`{"confirmResize":null}`, http.StatusConflict), "Service is unavailable at this time.")
	assert.Contains(t, show(), `"status":"VERIFY_RESIZE"`)
}

func TestGophercloudForcedDownHostRefusesResize(t *testing.T) {
	instance := startServer(t, "")
	client := newProjectClients(t, authenticate(t, instance)).compute
	admin := issueAdminToken(t, instance, "").ID
	status, _, body := computeVersionCall(t, instance, admin, "2.11", http.MethodPut, "/os-services/force-down",
		`{"host":"sandstack","binary":"nova-compute","forced_down":true}`)
	require.Equal(t, http.StatusOK, status, "%s", body)

	err := servers.Resize(t.Context(), client, fixtureServerID, servers.ResizeOpts{FlavorRef: "2"}).ExtractErr()

	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusConflict), "%v", err)
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/views/servers.py#L355-L456
func TestComputeServerViewFollowsServiceStateWire(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	server := "/servers/" + fixtureServerID
	update := func(action, body string) {
		t.Helper()
		status, _, response := computeVersionCall(t, instance, admin, "2.11", http.MethodPut, "/os-services/"+action,
			`{"host":"sandstack","binary":"nova-compute"`+body+`}`)
		require.Equal(t, http.StatusOK, status, "%s", response)
	}
	show := func() string {
		t.Helper()
		status, _, body := computeVersionCall(t, instance, admin, "2.16", http.MethodGet, server, "")
		require.Equal(t, http.StatusOK, status, "%s", body)
		return string(body)
	}

	assert.Contains(t, show(), `"host_status":"UP"`)
	update("disable", "")
	assert.Contains(t, show(), `"host_status":"MAINTENANCE"`)
	update("force-down", `,"forced_down":true`)
	assert.Contains(t, show(), `"host_status":"DOWN"`)
	assert.Contains(t, show(), `"progress":0`)
}
