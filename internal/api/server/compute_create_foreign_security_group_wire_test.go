package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumes"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/security/groups"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/network/security_group_api.py#L54-L77
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/network/neutron.py#L797-L905
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L2535-L2609
func TestAdministratorCreatesServerWithForeignSecurityGroupWire(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	clients := newBootClients(t, instance)
	prepareBootNetwork(t, clients.network)
	member, projectID := primaryComputeToken(t, instance)
	admin := computeRoleToken(t, instance, projectID, "admin")
	owner, err := openstack.NewNetworkV2(authenticateSecond(t, instance),
		gophercloud.EndpointOpts{Region: "RegionOne", Availability: gophercloud.AvailabilityPublic})
	require.NoError(t, err)
	group, err := groups.Create(t.Context(), owner, groups.CreateOpts{Name: "foreign"}).Extract()
	require.NoError(t, err)
	create := func(token, name, extra string) (int, http.Header, []byte) {
		t.Helper()
		return computeVersionCall(t, instance, token, "2.37", http.MethodPost, "/servers",
			`{"server":{"name":"guest","flavorRef":"1","security_groups":[{"name":"`+name+`"}],`+extra+`}}`)
	}
	boot := func(extra string) (string, map[string]json.RawMessage) {
		t.Helper()
		status, _, body := create(admin, group.ID, extra)
		require.Equal(t, http.StatusAccepted, status, "%s", body)
		id := createdServerID(t, body)
		status, _, body = computeVersionCall(t, instance, admin, "2.37", http.MethodGet, "/servers/"+id, "")
		require.Equal(t, http.StatusOK, status, "%s", body)
		return id, decodeComputeObject(t, body, "server")
	}
	image := fmt.Sprintf(`"imageRef":%q`, fixtureImageID)

	for token, name := range map[string]string{member: group.ID, admin: "foreign"} {
		status, headers, body := create(token, name, image+`,"networks":"auto"`)
		requireNovaMessage(t, http.StatusBadRequest, "badRequest", "Security group "+name+" not found.",
			status, headers, body)
	}

	volumeID := createBootableVolume(t, instance, clients.volume)
	retriedID, retried := boot(`"networks":"auto","block_device_mapping_v2":[{"boot_index":0,"uuid":"` + volumeID +
		`","source_type":"volume","destination_type":"volume","delete_on_termination":true}]`)
	_, forced := boot(image + `,"networks":"auto","availability_zone":"nova:sandstack"`)
	_, unconnected := boot(image + `,"networks":"none"`)

	assert.Equal(t, `"ERROR"`, string(retried["status"]))
	assert.Contains(t, string(retried["fault"]), "Exceeded maximum number of retries. Exhausted all hosts available "+
		"for retrying build failures for instance "+retriedID+".")
	assert.Equal(t, `"ERROR"`, string(forced["status"]))
	assert.Contains(t, string(forced["fault"]), `"Security group `+group.ID+` not found."`)
	assert.Equal(t, `"ACTIVE"`, string(unconnected["status"]))

	kept, err := volumes.Get(t.Context(), clients.volume, volumeID).Extract()
	require.NoError(t, err)
	assert.Equal(t, "available", kept.Status)

	status, _, body := computeVersionCall(t, instance, admin, "2.37", http.MethodDelete, "/servers/"+retriedID, "")
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	_, err = volumes.Get(t.Context(), clients.volume, volumeID).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
}
