package server_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func createdServerID(t *testing.T, body []byte) string {
	t.Helper()
	var serverID string
	require.NoError(t, json.Unmarshal(decodeComputeObject(t, body, "server")["id"], &serverID))
	return serverID
}

func decodeComputeList(t *testing.T, body []byte, envelope string) []map[string]json.RawMessage {
	t.Helper()
	var decoded map[string][]map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(body, &decoded))
	return decoded[envelope]
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/volume_attachments.py#L36-L76
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/volume_attachments.py#L264-L274
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/attach_interfaces.py#L34-L110
func TestComputeDeviceTagsInAttachmentViewsWire(t *testing.T) {
	instance := startServer(t, "")
	clients := newBootClients(t, instance)
	prepareBootNetwork(t, clients.network)
	token := clients.compute.ProviderClient.Token()
	rootID := createBootableVolume(t, instance, clients.volume)
	status, _, body := computeVersionCall(t, instance, token, "2.70", http.MethodPost, "/servers",
		`{"server":{"name":"tagged","flavorRef":"1","networks":[{"uuid":"`+fixtureNetworkID+`","tag":"nic1"}],`+
			`"block_device_mapping_v2":[{"source_type":"volume","destination_type":"volume","uuid":"`+rootID+
			`","boot_index":0,"tag":"root"}]}}`)
	require.Equal(t, http.StatusAccepted, status, "%s", body)
	serverID := createdServerID(t, body)
	waitForServer(t, clients.compute, serverID, "ACTIVE")
	server := "/servers/" + serverID

	status, _, attached := computeVersionCall(t, instance, token, "2.70", http.MethodPost,
		server+"/os-volume_attachments", `{"volumeAttachment":{"volumeId":"`+fixtureVolumeID+`","tag":"data"}}`)
	_, _, volumes := computeVersionCall(t, instance, token, "2.70", http.MethodGet, server+"/os-volume_attachments", "")
	_, _, olderVolumes := computeVersionCall(t, instance, token, "2.69", http.MethodGet,
		server+"/os-volume_attachments", "")
	_, _, rootShown := computeVersionCall(t, instance, token, "2.70", http.MethodGet,
		server+"/os-volume_attachments/"+rootID, "")
	interfaceStatus, _, plugged := computeVersionCall(t, instance, token, "2.70", http.MethodPost,
		server+"/os-interface", `{"interfaceAttachment":{"net_id":"`+fixtureNetworkID+`"}}`)
	_, _, interfaces := computeVersionCall(t, instance, token, "2.70", http.MethodGet, server+"/os-interface", "")
	_, _, olderInterfaces := computeVersionCall(t, instance, token, "2.69", http.MethodGet, server+"/os-interface", "")

	require.Equal(t, http.StatusOK, status, "%s", attached)
	assert.JSONEq(t, `"data"`, string(decodeComputeObject(t, attached, "volumeAttachment")["tag"]))
	tags := map[string]string{}
	for _, item := range decodeComputeList(t, volumes, "volumeAttachments") {
		var volumeID string
		require.NoError(t, json.Unmarshal(item["volumeId"], &volumeID))
		tags[volumeID] = string(item["tag"])
	}
	assert.Equal(t, map[string]string{rootID: `"root"`, fixtureVolumeID: `"data"`}, tags)
	for _, item := range decodeComputeList(t, olderVolumes, "volumeAttachments") {
		assert.NotContains(t, item, "tag")
	}
	assert.JSONEq(t, `"root"`, string(decodeComputeObject(t, rootShown, "volumeAttachment")["tag"]))
	require.Equal(t, http.StatusOK, interfaceStatus, "%s", plugged)
	assert.JSONEq(t, `null`, string(decodeComputeObject(t, plugged, "interfaceAttachment")["tag"]))
	listed := decodeComputeList(t, interfaces, "interfaceAttachments")
	require.Len(t, listed, 2)
	var interfaceTags []string
	for _, item := range listed {
		interfaceTags = append(interfaceTags, string(item["tag"]))
	}
	assert.ElementsMatch(t, []string{`"nic1"`, `null`}, interfaceTags)
	for _, item := range decodeComputeList(t, olderInterfaces, "interfaceAttachments") {
		assert.NotContains(t, item, "tag")
	}
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/views/servers.py#L445-L448
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/views/servers.py#L816-L823
func TestComputeServerGroupsInServerViewsWire(t *testing.T) {
	instance := startServer(t, "")
	token, _ := primaryComputeToken(t, instance)
	status, _, body := computeVersionCall(t, instance, token, "2.71", http.MethodPost, "/os-server-groups",
		`{"server_group":{"name":"pair","policy":"affinity"}}`)
	require.Equal(t, http.StatusOK, status, "%s", body)
	var groupID string
	require.NoError(t, json.Unmarshal(decodeComputeObject(t, body, "server_group")["id"], &groupID))
	status, _, body = computeVersionCall(t, instance, token, "2.71", http.MethodPost, "/servers",
		`{"server":{"name":"member","imageRef":"`+fixtureImageID+`","flavorRef":"1","networks":"none"},`+
			`"os:scheduler_hints":{"group":"`+groupID+`"}}`)
	require.Equal(t, http.StatusAccepted, status, "%s", body)
	server := "/servers/" + createdServerID(t, body)

	_, _, shown := computeVersionCall(t, instance, token, "2.71", http.MethodGet, server, "")
	_, _, older := computeVersionCall(t, instance, token, "2.70", http.MethodGet, server, "")
	_, _, fixture := computeVersionCall(t, instance, token, "2.71", http.MethodGet, "/servers/"+fixtureServerID, "")
	_, _, updated := computeVersionCall(t, instance, token, "2.71", http.MethodPut, server,
		`{"server":{"name":"renamed"}}`)
	_, _, detailed := computeVersionCall(t, instance, token, "2.71", http.MethodGet, "/servers/detail", "")

	assert.JSONEq(t, `["`+groupID+`"]`, string(decodeComputeObject(t, shown, "server")["server_groups"]))
	assert.NotContains(t, decodeComputeObject(t, older, "server"), "server_groups")
	assert.JSONEq(t, `[]`, string(decodeComputeObject(t, fixture, "server")["server_groups"]))
	assert.JSONEq(t, `["`+groupID+`"]`, string(decodeComputeObject(t, updated, "server")["server_groups"]))
	for _, item := range decodeComputeList(t, detailed, "servers") {
		assert.NotContains(t, item, "server_groups")
	}
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/lock_server.py#L30-L50
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/lock_server.py#L22-L37
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/servers.py#L614-L619
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L5170-L5216
func TestComputeLockedReasonWire(t *testing.T) {
	instance := startServer(t, "")
	token, _ := primaryComputeToken(t, instance)
	action := "/servers/" + fixtureServerID + "/action"
	for _, test := range []struct {
		name string
		body string
	}{
		{"string", `{"lock":"x"}`},
		{"empty reason", `{"lock":{"locked_reason":""}}`},
		{"long reason", `{"lock":{"locked_reason":"` + strings.Repeat("x", 256) + `"}}`},
		{"unknown field", `{"lock":{"reason":"x"}}`},
	} {
		t.Run(test.name, func(t *testing.T) {
			status, headers, body := computeVersionCall(t, instance, token, "2.73", http.MethodPost, action, test.body)

			requireNovaFault(t, http.StatusBadRequest, "badRequest", status, headers, body)
		})
	}
	status, _, body := computeVersionCall(t, instance, token, "2.72", http.MethodPost, action, `{"lock":"x"}`)
	require.Equal(t, http.StatusAccepted, status, "%s", body)
	status, _, body = computeVersionCall(t, instance, token, "2.72", http.MethodPost, action, `{"unlock":null}`)
	require.Equal(t, http.StatusAccepted, status, "%s", body)

	status, _, body = computeVersionCall(t, instance, token, "2.73", http.MethodPost, action,
		`{"lock":{"locked_reason":"maintenance"}}`)
	require.Equal(t, http.StatusAccepted, status, "%s", body)
	_, _, shown := computeVersionCall(t, instance, token, "2.73", http.MethodGet, "/servers/"+fixtureServerID, "")
	_, _, older := computeVersionCall(t, instance, token, "2.72", http.MethodGet, "/servers/"+fixtureServerID, "")
	lockedStatus, _, locked := computeVersionCall(t, instance, token, "2.73", http.MethodGet,
		"/servers/detail?locked=true", "")
	_, _, unlocked := computeVersionCall(t, instance, token, "2.73", http.MethodGet, "/servers?locked=false", "")
	invalidStatus, invalidHeaders, invalid := computeVersionCall(t, instance, token, "2.73", http.MethodGet,
		"/servers?locked=maybe", "")
	earlyStatus, _, early := computeVersionCall(t, instance, token, "2.72", http.MethodGet,
		"/servers?locked=maybe", "")
	sortedStatus, _, sorted := computeVersionCall(t, instance, token, "2.73", http.MethodGet,
		"/servers?sort_key=locked&sort_dir=desc", "")
	directionStatus, directionHeaders, direction := computeVersionCall(t, instance, token, "2.73", http.MethodGet,
		"/servers?sort_key=locked&sort_dir=up", "")
	status, _, body = computeVersionCall(t, instance, token, "2.73", http.MethodPost, action, `{"unlock":null}`)
	require.Equal(t, http.StatusAccepted, status, "%s", body)
	_, _, cleared := computeVersionCall(t, instance, token, "2.73", http.MethodGet, "/servers/"+fixtureServerID, "")

	assert.JSONEq(t, `"maintenance"`, string(decodeComputeObject(t, shown, "server")["locked_reason"]))
	assert.NotContains(t, decodeComputeObject(t, older, "server"), "locked_reason")
	require.Equal(t, http.StatusOK, lockedStatus, "%s", locked)
	lockedServers := decodeComputeList(t, locked, "servers")
	require.Len(t, lockedServers, 1)
	assert.JSONEq(t, `"maintenance"`, string(lockedServers[0]["locked_reason"]))
	assert.Empty(t, decodeComputeList(t, unlocked, "servers"))
	requireNovaMessage(t, http.StatusBadRequest, "badRequest",
		"Unrecognized value 'maybe', acceptable values are: "+
			"'0', '1', 'f', 'false', 'n', 'no', 'off', 'on', 't', 'true', 'y', 'yes'",
		invalidStatus, invalidHeaders, invalid)
	require.Equal(t, http.StatusOK, earlyStatus, "%s", early)
	require.Equal(t, http.StatusOK, sortedStatus, "%s", sorted)
	assert.Len(t, decodeComputeList(t, sorted, "servers"), 1)
	requireNovaMessage(t, http.StatusBadRequest, "badRequest",
		"Invalid input received: Unknown sort direction, must be 'desc' or 'asc'",
		directionStatus, directionHeaders, direction)
	assert.JSONEq(t, `null`, string(decodeComputeObject(t, cleared, "server")["locked_reason"]))
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/servers.py#L671-L697
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L1267-L1307
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/policies/servers.py#L236-L253
func TestComputeRequestedDestinationWire(t *testing.T) {
	instance := startServer(t, "")
	member, projectID := primaryComputeToken(t, instance)
	admin := computeRoleToken(t, instance, projectID, "admin")
	create := func(token, version, fields string) (int, http.Header, []byte) {
		t.Helper()
		return computeVersionCall(t, instance, token, version, http.MethodPost, "/servers",
			`{"server":{"name":"placed","imageRef":"`+fixtureImageID+`","flavorRef":"1","networks":"none"`+
				fields+`}}`)
	}

	earlyStatus, earlyHeaders, early := create(admin, "2.73", `,"host":"sandstack"`)
	invalidStatus, invalidHeaders, invalid := create(admin, "2.74", `,"host":"bad host"`)
	memberStatus, memberHeaders, refused := create(member, "2.74", `,"host":"sandstack"`)
	missingStatus, missingHeaders, missing := create(admin, "2.74", `,"host":"elsewhere"`)
	nodeStatus, nodeHeaders, node := create(admin, "2.74", `,"host":"sandstack","hypervisor_hostname":"other"`)
	placedStatus, _, placed := create(admin, "2.74", `,"host":"sandstack","hypervisor_hostname":"sandstack"`)

	requireNovaMessage(t, http.StatusBadRequest, "badRequest",
		"Invalid input for field/attribute server. Value: {'name': 'placed', 'imageRef': '"+fixtureImageID+
			"', 'flavorRef': '1', 'networks': 'none', 'host': 'sandstack'}. "+
			"Additional properties are not allowed ('host' was unexpected)", earlyStatus, earlyHeaders, early)
	requireNovaMessage(t, http.StatusBadRequest, "badRequest", "Invalid input for field/attribute host. Value: bad host. 'bad host' does not match "+
		"'^[a-zA-Z0-9-._]*$'",
		invalidStatus, invalidHeaders, invalid)
	requireNovaMessage(t, http.StatusForbidden, "forbidden",
		"Policy doesn't allow compute:servers:create:requested_destination to be performed.",
		memberStatus, memberHeaders, refused)
	requireNovaMessage(t, http.StatusBadRequest, "badRequest", "Compute host elsewhere could not be found.",
		missingStatus, missingHeaders, missing)
	requireNovaMessage(t, http.StatusBadRequest, "badRequest", "Compute host sandstack could not be found.",
		nodeStatus, nodeHeaders, node)
	assert.Equal(t, http.StatusAccepted, placedStatus, "%s", placed)
}
