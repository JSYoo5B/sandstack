package server_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumes"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/subnets"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/servers.py#L783-L920
func TestNovaMultipleServerCreateWire(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	clients := newBootClients(t, instance)
	projectPath := computePath + "/" + routerProjectID(t, provider)
	auth := map[string]string{"X-Auth-Token": provider.Token()}
	_, err := subnets.Create(t.Context(), clients.network, subnets.CreateOpts{
		NetworkID: fixtureNetworkID, CIDR: "10.20.0.0/24", IPVersion: gophercloud.IPv4,
	}).Extract()
	require.NoError(t, err)
	volume, err := volumes.Create(t.Context(), clients.volume, volumes.CreateOpts{Size: 1}, nil).Extract()
	require.NoError(t, err)
	require.NoError(t, volumes.SetBootable(
		t.Context(), clients.volume, volume.ID, volumes.BootableOpts{Bootable: true}).ExtractErr())
	create := func(fields string) (int, http.Header, []byte) {
		t.Helper()
		image := `,"imageRef":"` + fixtureImageID + `"`
		if strings.Contains(fields, "block_device_mapping_v2") {
			image = ""
		}
		body := `{"server":{"name":"web","flavorRef":"1"` + image + fields + `}}`
		return request(t, instance, http.MethodPost, projectPath+"/servers", body, auth)
	}

	for _, test := range []struct {
		fields  string
		status  int
		code    string
		message string
	}{
		{`,"return_reservation_id":0`, 400, "badRequest",
			"Invalid input for field/attribute return_reservation_id. Value: 0. 0 is not of type 'boolean', 'string'"},
		{`,"return_reservation_id":null`, 400, "badRequest",
			"Invalid input for field/attribute return_reservation_id. Value: None. None is not of type 'boolean', 'string'"},
		{`,"min_count":2,"networks":[{"uuid":"` + fixtureNetworkID + `","fixed_ip":"10.20.0.9"}]`,
			400, "badRequest",
			"Failed to launch instances: max_count cannot be greater than 1 if an fixed_ip is specified."},
		{`,"max_count":2,"networks":[{"port":"00000000-0000-4000-8000-000000000000"}]`,
			400, "badRequest",
			"Failed to launch instances: Unable to launch multiple instances with a single configured port ID. " +
				"Please launch your instance one by one with different ports."},
		{`,"max_count":2,"block_device_mapping_v2":[{"source_type":"volume","destination_type":"volume",` +
			`"uuid":"` + volume.ID + `","boot_index":0}]`,
			400, "badRequest", "Cannot attach one or more volumes to multiple instances"},
		{`,"min_count":11,"max_count":12`, 403, "forbidden",
			"Quota exceeded for instances: Requested 11-12, but already used 1 of 10 instances"},
	} {
		status, headers, response := create(test.fields)
		requireNovaFault(t, test.status, test.code, status, headers, response)
		var fault map[string]struct {
			Message string `json:"message"`
		}
		require.NoError(t, json.Unmarshal(response, &fault))
		assert.Equal(t, test.message, fault[test.code].Message, test.fields)
	}

	status, headers, response := create(`,"min_count":"2","return_reservation_id":"False"`)
	require.Equal(t, http.StatusAccepted, status, string(response))
	assert.Empty(t, headers.Get("Location"))
	var reserved map[string]string
	require.NoError(t, json.Unmarshal(response, &reserved))
	require.Len(t, reserved, 1)
	assert.Regexp(t, `^r-[0-9a-z]{8}$`, reserved["reservation_id"])

	status, _, response = create(`,"min_count":1,"max_count":20,"return_reservation_id":false`)
	require.Equal(t, http.StatusAccepted, status, string(response))
	assert.Contains(t, string(response), `"adminPass"`)
	status, headers, response = create("")
	requireNovaFault(t, 403, "forbidden", status, headers, response)

	listed := func(query string) []servers.Server {
		t.Helper()
		status, _, response := request(t, instance, http.MethodGet, projectPath+"/servers/detail"+query, "", auth)
		require.Equal(t, http.StatusOK, status, string(response))
		var page struct {
			Servers []servers.Server `json:"servers"`
		}
		require.NoError(t, json.Unmarshal(response, &page))
		return page.Servers
	}
	assert.Len(t, listed(""), 10)
	batch := listed("?reservation_id=" + reserved["reservation_id"])
	require.Len(t, batch, 2)
	names := []string{batch[0].Name, batch[1].Name}
	assert.ElementsMatch(t, []string{"web-1", "web-2"}, names)
	assert.Empty(t, listed("?reservation_id=r-missing0"))
}

func TestGophercloudBootsMultipleNovaServers(t *testing.T) {
	instance := startServer(t, "")
	clients := newBootClients(t, instance)
	_, err := subnets.Create(t.Context(), clients.network, subnets.CreateOpts{
		NetworkID: fixtureNetworkID, CIDR: "10.20.0.0/24", IPVersion: gophercloud.IPv4,
	}).Extract()
	require.NoError(t, err)

	first, err := servers.Create(t.Context(), clients.compute, servers.CreateOpts{
		Name: "node", ImageRef: fixtureImageID, FlavorRef: "1", Min: 3, Max: 3,
	}, nil).Extract()
	require.NoError(t, err)
	pages, err := servers.List(clients.compute, servers.ListOpts{}).AllPages(t.Context())
	require.NoError(t, err)
	found, err := servers.ExtractServers(pages)
	require.NoError(t, err)

	require.Len(t, found, 4)
	names := map[string]string{}
	for _, server := range found {
		names[server.ID] = server.Name
	}
	assert.Equal(t, "node-1", names[first.ID])
	assert.ElementsMatch(t, []string{"fixture-server", "node-1", "node-2", "node-3"},
		[]string{found[0].Name, found[1].Name, found[2].Name, found[3].Name})
}
