package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/servers.py#L1497-L1526
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L3265-L3332
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/db/main/api.py#L1826-L1838
func TestComputeServerColumnFiltersWire(t *testing.T) {
	instance := startServer(t, "")
	clients := newBootClients(t, instance)
	prepareBootNetwork(t, clients.network)
	member := clients.compute.ProviderClient.Token()
	_, projectID := primaryComputeToken(t, instance)
	admin := computeRoleToken(t, instance, projectID, "admin")
	otherID := bootImageServer(t, clients.compute, "other", fixtureImageID)
	lockStatus, _, locked := computeVersionCall(t, instance, admin, "2.1", http.MethodPost,
		"/servers/"+otherID+"/action", `{"lock":null}`)
	require.Equal(t, http.StatusAccepted, lockStatus, "%s", locked)
	list := func(token, query string) []string {
		t.Helper()
		status, _, body := computeVersionCall(t, instance, token, "2.83", http.MethodGet, "/servers?"+query, "")
		require.Equal(t, http.StatusOK, status, "%s: %s", query, body)
		var ids []string
		for _, item := range decodeComputeList(t, body, "servers") {
			var id string
			require.NoError(t, json.Unmarshal(item["id"], &id))
			ids = append(ids, id)
		}
		return ids
	}
	both := []string{otherID, fixtureServerID}
	address := serverAddress(t, clients.compute, otherID)

	for query, want := range map[string][]string{
		"uuid=" + otherID:                            {otherID},
		"uuid=" + otherID[:8]:                        nil,
		"host=sandstack":                             both,
		"host=sand":                                  nil,
		"node=%5Esand":                               both,
		"node=elsewhere":                             nil,
		"display_name=%5Eoth":                        {otherID},
		"display_name=%5Eoth&name=fixture":           {fixtureServerID},
		"name=fixture&display_name=%5Eoth":           {otherID},
		"image_ref=" + fixtureImageID:                both,
		"image_ref=missing":                          nil,
		"display_description=%5Eother%24":            {otherID},
		"description=nothing-matches-this":           both,
		"locked_by=owner":                            {otherID},
		"root_device_name=vda":                       both,
		"kernel_id=%5E%24&ramdisk_id=%5E%24":         both,
		"kernel_id=.":                                nil,
		"access_ip_v4=.":                             nil,
		"access_ip_v6=.":                             nil,
		"auto_disk_config=0&launch_index=%5E0%24":    both,
		"auto_disk_config=1":                         nil,
		"launch_index=%28":                           nil,
		"ip=" + address + "&uuid=" + fixtureServerID: both,
		"ip=203.0.113&uuid=" + otherID:               nil,
		"uuid=" + otherID + "&locked_by=%5Eadmin%24": nil,
	} {
		assert.ElementsMatch(t, want, list(admin, query), query)
	}

	for _, query := range []string{
		"uuid=" + otherID, "host=elsewhere", "node=elsewhere", "display_name=elsewhere", "image_ref=missing",
		"display_description=elsewhere", "locked_by=admin", "root_device_name=elsewhere", "kernel_id=.",
		"access_ip_v4=.", "auto_disk_config=1", "launch_index=1",
	} {
		assert.ElementsMatch(t, both, list(member, query), query)
	}

	for _, query := range []string{"name=", "display_name=", "node="} {
		status, headers, body := computeVersionCall(t, instance, member, "2.1", http.MethodGet, "/servers?"+query, "")

		field := query[:len(query)-1]
		requireNovaMessage(t, http.StatusBadRequest, "badRequest",
			"Invalid input for query parameters "+field+". Value: . '' is not a 'regex'", status, headers, body)
	}
}

func serverAddress(t *testing.T, client *gophercloud.ServiceClient, serverID string) string {
	t.Helper()
	pages, err := servers.ListAddresses(client, serverID).AllPages(t.Context())
	require.NoError(t, err)
	networks, err := servers.ExtractAddresses(pages)
	require.NoError(t, err)
	for _, addresses := range networks {
		for _, address := range addresses {
			return address.Address
		}
	}
	require.FailNow(t, "server has no address")
	return ""
}

// https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/compute/v2/servers/requests.go#L13-L80
func TestGophercloudFiltersServersByHost(t *testing.T) {
	instance := startServer(t, "")
	client := adminComputeClient(t, instance, "2.1")
	_, projectID := primaryComputeToken(t, instance)
	client.ProviderClient.TokenID = computeRoleToken(t, instance, projectID, "admin")
	count := func(host string) int {
		t.Helper()
		pages, err := servers.List(client, servers.ListOpts{Host: host}).AllPages(t.Context())
		require.NoError(t, err)
		listed, err := servers.ExtractServers(pages)
		require.NoError(t, err)
		return len(listed)
	}

	assert.Equal(t, 1, count("sandstack"))
	assert.Zero(t, count("elsewhere"))
}
