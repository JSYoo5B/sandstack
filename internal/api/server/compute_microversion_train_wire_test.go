package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/keypairs.py#L107-L118
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/limits.py#L30-L31
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/quota_sets.py#L95-L105
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/server_groups.py#L93-L94
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/volume_attachments.py#L32-L33
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/flavors.py#L117-L139
func TestComputeUnknownQueryParametersWire(t *testing.T) {
	instance := startServer(t, "")
	member, projectID := primaryComputeToken(t, instance)
	server := "/servers/" + fixtureServerID

	for _, test := range []struct {
		name    string
		method  string
		path    string
		message string
	}{
		{"key pair list", http.MethodGet, "/os-keypairs?limit=1&foo=1",
			"Additional properties are not allowed ('foo' was unexpected)"},
		{"key pair show", http.MethodGet, "/os-keypairs/missing?limit=1",
			"Additional properties are not allowed ('limit' was unexpected)"},
		{"key pair delete", http.MethodDelete, "/os-keypairs/missing?foo=1&bar=2",
			"Additional properties are not allowed ('foo', 'bar' were unexpected)"},
		{"limits", http.MethodGet, "/limits?reserved=1",
			"Additional properties are not allowed ('reserved' was unexpected)"},
		{"quota set", http.MethodGet, "/os-quota-sets/" + projectID + "?foo=1",
			"Additional properties are not allowed ('foo' was unexpected)"},
		{"quota set detail", http.MethodGet, "/os-quota-sets/" + projectID + "/detail?foo=1",
			"Additional properties are not allowed ('foo' was unexpected)"},
		{"quota set update", http.MethodPut, "/os-quota-sets/" + projectID + "?foo=1",
			"Additional properties are not allowed ('foo' was unexpected)"},
		{"quota set delete", http.MethodDelete, "/os-quota-sets/" + projectID + "?foo=1",
			"Additional properties are not allowed ('foo' was unexpected)"},
		{"server groups", http.MethodGet, "/os-server-groups?limit=1&foo=1",
			"Additional properties are not allowed ('foo' was unexpected)"},
		{"volume attachments", http.MethodGet, server + "/os-volume_attachments?foo=1",
			"Additional properties are not allowed ('foo' was unexpected)"},
		{"flavors", http.MethodGet, "/flavors?foo=1",
			"Additional properties are not allowed ('foo' was unexpected)"},
		{"flavor details", http.MethodGet, "/flavors/detail?foo=1",
			"Additional properties are not allowed ('foo' was unexpected)"},
	} {
		t.Run(test.name, func(t *testing.T) {
			status, headers, body := computeVersionCall(t, instance, member, "2.75", test.method, test.path, "")

			requireNovaMessage(t, http.StatusBadRequest, "badRequest", test.message, status, headers, body)
		})
	}

	keyPairsStatus, _, keyPairs := computeVersionCall(t, instance, member, "2.74", http.MethodGet,
		"/os-keypairs?foo=1", "")
	limitsStatus, _, limits := computeVersionCall(t, instance, member, "2.74", http.MethodGet, "/limits?foo=1", "")
	groupsStatus, _, groups := computeVersionCall(t, instance, member, "2.75", http.MethodGet,
		"/os-server-groups?limit=1&offset=0&all_projects=0", "")
	quotaStatus, _, quota := computeVersionCall(t, instance, member, "2.75", http.MethodGet,
		"/os-quota-sets/"+projectID+"?user_id=someone", "")
	flavorStatus, _, flavor := computeVersionCall(t, instance, member, "2.74", http.MethodGet,
		"/flavors?foo=1", "")

	require.Equal(t, http.StatusOK, keyPairsStatus, "%s", keyPairs)
	require.Equal(t, http.StatusOK, limitsStatus, "%s", limits)
	require.Equal(t, http.StatusOK, groupsStatus, "%s", groups)
	require.Equal(t, http.StatusOK, quotaStatus, "%s", quota)
	require.Equal(t, http.StatusOK, flavorStatus, "%s", flavor)
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/views/flavors.py#L68-L69
func TestComputeFlavorSwapDefaultWire(t *testing.T) {
	instance := startServer(t, "")
	member, _ := primaryComputeToken(t, instance)

	_, _, current := computeVersionCall(t, instance, member, "2.75", http.MethodGet, "/flavors/1", "")
	_, _, older := computeVersionCall(t, instance, member, "2.74", http.MethodGet, "/flavors/1", "")
	_, _, listed := computeVersionCall(t, instance, member, "2.75", http.MethodGet, "/flavors/detail", "")

	assert.JSONEq(t, `0`, string(decodeComputeObject(t, current, "flavor")["swap"]))
	assert.JSONEq(t, `""`, string(decodeComputeObject(t, older, "flavor")["swap"]))
	for _, item := range decodeComputeList(t, listed, "flavors") {
		assert.NotEqual(t, `""`, string(item["swap"]))
	}
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/servers.py#L1044-L1075
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/servers.py#L1376-L1419
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/views/servers.py#L355-L388
func TestComputeFullServerViewOnUpdateAndRebuildWire(t *testing.T) {
	instance := startServer(t, "")
	member, projectID := primaryComputeToken(t, instance)
	admin := computeRoleToken(t, instance, projectID, "admin")
	server := "/servers/" + fixtureServerID
	rebuild := `{"rebuild":{"imageRef":"` + fixtureImageID + `","user_data":"aGVsbG8="}}`

	_, _, memberUpdated := computeVersionCall(t, instance, member, "2.75", http.MethodPut, server,
		`{"server":{"name":"renamed"}}`)
	_, _, adminUpdated := computeVersionCall(t, instance, admin, "2.75", http.MethodPut, server,
		`{"server":{"name":"renamed"}}`)
	_, _, olderUpdated := computeVersionCall(t, instance, member, "2.74", http.MethodPut, server,
		`{"server":{"name":"renamed"}}`)
	rebuildStatus, _, rebuilt := computeVersionCall(t, instance, admin, "2.75", http.MethodPost,
		server+"/action", rebuild)
	_, _, olderRebuilt := computeVersionCall(t, instance, member, "2.74", http.MethodPost,
		server+"/action", rebuild)

	updated := decodeComputeObject(t, memberUpdated, "server")
	for _, key := range []string{
		"OS-EXT-AZ:availability_zone", "config_drive", "key_name", "OS-SRV-USG:launched_at",
		"OS-SRV-USG:terminated_at", "OS-EXT-STS:vm_state", "OS-EXT-STS:power_state",
		"OS-EXT-STS:task_state", "os-extended-volumes:volumes_attached", "server_groups", "locked_reason",
	} {
		assert.Contains(t, updated, key)
	}
	assert.NotContains(t, updated, "OS-EXT-SRV-ATTR:host")
	assert.NotContains(t, updated, "host_status")
	assert.JSONEq(t, `"renamed"`, string(updated["name"]))
	adminView := decodeComputeObject(t, adminUpdated, "server")
	assert.Contains(t, adminView, "OS-EXT-SRV-ATTR:host")
	assert.Contains(t, adminView, "OS-EXT-SRV-ATTR:user_data")
	assert.Contains(t, adminView, "host_status")
	assert.NotContains(t, decodeComputeObject(t, olderUpdated, "server"), "OS-EXT-STS:vm_state")

	require.Equal(t, http.StatusAccepted, rebuildStatus, "%s", rebuilt)
	rebuiltView := decodeComputeObject(t, rebuilt, "server")
	assert.JSONEq(t, `"REBUILD"`, string(rebuiltView["status"]))
	assert.JSONEq(t, `0`, string(rebuiltView["progress"]))
	assert.JSONEq(t, `"rebuilding"`, string(rebuiltView["OS-EXT-STS:task_state"]))
	assert.JSONEq(t, `"aGVsbG8="`, string(rebuiltView["user_data"]))
	assert.Contains(t, rebuiltView, "adminPass")
	assert.Contains(t, rebuiltView, "OS-EXT-SRV-ATTR:hostname")
	assert.Contains(t, rebuiltView, "OS-EXT-AZ:availability_zone")
	assert.NotContains(t, rebuiltView, "OS-EXT-SRV-ATTR:user_data")
	assert.NotContains(t, decodeComputeObject(t, olderRebuilt, "server"), "OS-EXT-STS:vm_state")
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/volume_attachments.py#L146-L152
func TestNovaVolumeAttachmentShowIgnoresQueryWire(t *testing.T) {
	instance := startServer(t, "")
	member, _ := primaryComputeToken(t, instance)
	server := "/servers/" + fixtureServerID
	status, body := attachFixtureVolume(t, instance, member, fixtureServerID, "2.1")
	require.Equal(t, http.StatusOK, status, "%s", body)

	for _, version := range []string{"2.1", "2.75", "2.102", "2.104"} {
		status, _, body := computeVersionCall(t, instance, member, version, http.MethodGet,
			server+"/os-volume_attachments/"+fixtureVolumeID+"?foo=1&limit=x", "")

		require.Equal(t, http.StatusOK, status, "%s: %s", version, body)
	}
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/volume_attachments.py#L17-L33
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/common.py#L215-L231
func TestNovaVolumeAttachmentListQueryWire(t *testing.T) {
	instance := startServer(t, "")
	member, _ := primaryComputeToken(t, instance)
	list := "/servers/" + fixtureServerID + "/os-volume_attachments"
	status, body := attachFixtureVolume(t, instance, member, fixtureServerID, "2.1")
	require.Equal(t, http.StatusOK, status, "%s", body)

	for _, test := range []struct {
		version, query string
		count          int
	}{
		{"2.1", "?foo=1", 1},
		{"2.74", "?foo=1&limit=0&offset=0", 1},
		{"2.75", "?limit=5", 1},
		{"2.101", "?offset=1", 0},
		{"2.1", "?offset=9999999999999999999&limit=1", 0},
	} {
		status, _, body := computeVersionCall(t, instance, member, test.version, http.MethodGet, list+test.query, "")

		require.Equal(t, http.StatusOK, status, "%s: %s", test.query, body)
		var listed struct {
			Attachments []json.RawMessage `json:"volumeAttachments"`
		}
		require.NoError(t, json.Unmarshal(body, &listed))
		assert.Len(t, listed.Attachments, test.count, "%s", test.query)
	}
	status, headers, body := computeVersionCall(t, instance, member, "2.1", http.MethodGet, list+"?limit=x", "")
	requireNovaMessage(t, http.StatusBadRequest, "badRequest",
		"Invalid input for query parameters limit. Value: x. 'x' does not match '^[0-9]*$'", status, headers, body)
}
