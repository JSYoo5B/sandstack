package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/attachinterfaces"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/networks"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/ports"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/subnets"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/network/neutron.py#L706-L770
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/attach_interfaces.py#L176-L204
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/conf/policies/port.py#L380-L396
func TestComputeForeignNetworkAndPortWire(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	member, projectID := primaryComputeToken(t, instance)
	admin := computeRoleToken(t, instance, projectID, "admin")
	owner, err := openstack.NewNetworkV2(authenticateSecond(t, instance),
		gophercloud.EndpointOpts{Region: "RegionOne", Availability: gophercloud.AvailabilityPublic})
	require.NoError(t, err)
	network, err := networks.Create(t.Context(), owner, networks.CreateOpts{Name: "foreign"}).Extract()
	require.NoError(t, err)
	_, err = subnets.Create(t.Context(), owner, subnets.CreateOpts{
		NetworkID: network.ID, CIDR: "10.30.0.0/24", IPVersion: gophercloud.IPv4,
	}).Extract()
	require.NoError(t, err)
	port, err := ports.Create(t.Context(), owner, ports.CreateOpts{NetworkID: network.ID}).Extract()
	require.NoError(t, err)

	create := func(token, requested string) (int, http.Header, []byte) {
		t.Helper()
		return computeVersionCall(t, instance, token, "2.96", http.MethodPost, "/servers",
			`{"server":{"name":"guest","imageRef":"`+fixtureImageID+`","flavorRef":"1","networks":[`+requested+`]}}`)
	}
	boot := func(requested string) (string, map[string]json.RawMessage) {
		t.Helper()
		status, _, body := create(admin, requested)
		require.Equal(t, http.StatusAccepted, status, "%s", body)
		var id string
		require.NoError(t, json.Unmarshal(decodeComputeObject(t, body, "server")["id"], &id))
		status, _, body = computeVersionCall(t, instance, admin, "2.96", http.MethodGet, "/servers/"+id, "")
		require.Equal(t, http.StatusOK, status, "%s", body)
		return id, decodeComputeObject(t, body, "server")
	}
	onNetwork, onPort := fmt.Sprintf(`{"uuid":%q}`, network.ID), fmt.Sprintf(`{"port":%q}`, port.ID)

	networkStatus, networkHeaders, hidden := create(member, onNetwork)
	portStatus, portHeaders, unknown := create(member, onPort)
	id, attachedServer := boot(onNetwork)
	failedID, failed := boot(onPort)
	interfaces := "/servers/" + id + "/os-interface"
	memberStatus, memberHeaders, refused := computeVersionCall(t, instance, member, "2.96", http.MethodPost,
		interfaces, fmt.Sprintf(`{"interfaceAttachment":{"port_id":%q}}`, port.ID))
	unusableStatus, unusableHeaders, unusable := computeVersionCall(t, instance, admin, "2.96", http.MethodPost,
		interfaces, fmt.Sprintf(`{"interfaceAttachment":{"port_id":%q}}`, port.ID))
	compute := newBootClients(t, instance).compute
	compute.ProviderClient.SetToken(admin)
	compute.ProviderClient.ReauthFunc = nil
	added, err := attachinterfaces.Create(t.Context(), compute, id,
		attachinterfaces.CreateOpts{NetworkID: network.ID}).Extract()
	require.NoError(t, err)

	requireNovaMessage(t, http.StatusBadRequest, "badRequest",
		"Network "+network.ID+" could not be found.", networkStatus, networkHeaders, hidden)
	requireNovaMessage(t, http.StatusBadRequest, "badRequest",
		"Port id "+port.ID+" could not be found.", portStatus, portHeaders, unknown)
	assert.Equal(t, `"ACTIVE"`, string(attachedServer["status"]))
	assert.Contains(t, string(attachedServer["addresses"]), `"foreign"`)
	assert.Equal(t, `"ERROR"`, string(failed["status"]))
	assert.Contains(t, string(failed["fault"]), "Exceeded maximum number of retries. Exhausted all hosts "+
		"available for retrying build failures for instance "+failedID+".")
	requireNovaMessage(t, http.StatusNotFound, "itemNotFound",
		"Port id "+port.ID+" could not be found.", memberStatus, memberHeaders, refused)
	requireNovaMessage(t, http.StatusBadRequest, "badRequest",
		"Port "+port.ID+" not usable for instance "+id+".", unusableStatus, unusableHeaders, unusable)
	assert.Equal(t, network.ID, added.NetID)
	owned, err := ports.Get(t.Context(), owner, port.ID).Extract()
	require.NoError(t, err)
	assert.Empty(t, owned.DeviceID)
}
