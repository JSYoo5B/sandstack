package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L653-L681
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/servers.py#L786-L800
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/scheduler/host_manager.py#L511-L542
func TestComputeForcedHostWire(t *testing.T) {
	instance := startServer(t, "")
	member, projectID := primaryComputeToken(t, instance)
	admin := computeRoleToken(t, instance, projectID, "admin")
	create := func(token, zone, fields string) (int, http.Header, []byte) {
		t.Helper()
		return computeVersionCall(t, instance, token, "2.96", http.MethodPost, "/servers",
			`{"server":{"name":"forced","imageRef":"`+fixtureImageID+`","flavorRef":"1","networks":"none",`+
				`"availability_zone":"`+zone+`"`+fields+`}}`)
	}
	show := func(zone string) map[string]json.RawMessage {
		t.Helper()
		status, _, body := create(admin, zone, "")
		require.Equal(t, http.StatusAccepted, status, "%s: %s", zone, body)
		var id string
		require.NoError(t, json.Unmarshal(decodeComputeObject(t, body, "server")["id"], &id))
		status, _, body = computeVersionCall(t, instance, admin, "2.96", http.MethodGet, "/servers/"+id, "")
		require.Equal(t, http.StatusOK, status, "%s", body)
		deleted, _, response := computeVersionCall(t, instance, admin, "2.96", http.MethodDelete, "/servers/"+id, "")
		require.Equal(t, http.StatusNoContent, deleted, "%s", response)
		return decodeComputeObject(t, body, "server")
	}

	memberStatus, memberHeaders, refused := create(member, "nova:sandstack", "")
	parseStatus, parseHeaders, unparsed := create(admin, "a:b:c:d", "")
	bothStatus, bothHeaders, both := create(admin, "nova::sandstack", `,"host":"sandstack"`)
	zoneStatus, zoneHeaders, zone := create(admin, "other::sandstack", `,"host":"sandstack"`)
	nodeZoneStatus, _, _ := create(admin, "other::", "")

	requireNovaMessage(t, http.StatusForbidden, "forbidden",
		"Policy doesn't allow os_compute_api:servers:create:forced_host to be performed.",
		memberStatus, memberHeaders, refused)
	requireNovaMessage(t, http.StatusBadRequest, "badRequest",
		"Invalid input received: Unable to parse availability_zone", parseStatus, parseHeaders, unparsed)
	mutuallyExclusive := "One mechanism with host and/or hypervisor_hostname and another mechanism " +
		"with zone:host:node are mutually exclusive."
	requireNovaMessage(t, http.StatusBadRequest, "badRequest", mutuallyExclusive, bothStatus, bothHeaders, both)
	requireNovaMessage(t, http.StatusBadRequest, "badRequest", mutuallyExclusive, zoneStatus, zoneHeaders, zone)
	assert.Equal(t, http.StatusBadRequest, nodeZoneStatus)

	for _, accepted := range []string{
		"nova:sandstack", "nova:SandStack", "nova:sandstack:sandstack", "nova::sandstack", ":sandstack",
		"other:sandstack",
	} {
		server := show(accepted)
		assert.Equal(t, `"ACTIVE"`, string(server["status"]), accepted)
		assert.Equal(t, `"nova"`, string(server["OS-EXT-AZ:availability_zone"]), accepted)
	}
	assert.Equal(t, `"nova"`, string(show("nova:sandstack")["pinned_availability_zone"]))
	assert.Equal(t, "null", string(show("other:sandstack")["pinned_availability_zone"]))
	for _, unplaced := range []string{
		"nova:elsewhere", "nova::Sandstack", "nova:sandstack:other", "other:elsewhere", "other:",
	} {
		server := show(unplaced)
		assert.Equal(t, `"ERROR"`, string(server["status"]), unplaced)
		var fault struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		}
		require.NoError(t, json.Unmarshal(server["fault"], &fault))
		assert.Equal(t, 500, fault.Code, unplaced)
		assert.Equal(t, "No valid host was found. ", fault.Message, unplaced)
	}
}

func TestGophercloudForcedHostRequiresAdmin(t *testing.T) {
	instance := startServer(t, "")
	clients := newBootClients(t, instance)

	_, err := servers.Create(t.Context(), clients.compute, servers.CreateOpts{
		Name: "forced", ImageRef: fixtureImageID, FlavorRef: "1", AvailabilityZone: "nova:sandstack",
	}, nil).Extract()

	assert.ErrorContains(t, err, "os_compute_api:servers:create:forced_host")
}
